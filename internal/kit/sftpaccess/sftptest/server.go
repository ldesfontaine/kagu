// Package sftptest est un serveur SFTP pour les essais : de vrais comptes à
// clé publique, un hôte dont on peut changer la clé, et pour chaque compte un
// dossier racine qu'il ne quitte pas (un compte « enfermé », comme le règle un
// fournisseur). Il ne sait que ce que les essais demandent : ouvrir et refermer
// un dossier. Deux comptes qui partagent un dossier racine ne sont pas enfermés
// l'un de l'autre : c'est le cas d'un fournisseur mal réglé.
package sftptest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Les types de paquets SFTP (version 3) que le serveur lit et rend.
const (
	packetInit     = 1
	packetVersion  = 2
	packetClose    = 4
	packetOpenDir  = 11
	packetRealPath = 16
	packetName     = 104
	packetStatus   = 101
	packetHandle   = 102

	statusOK         = 0
	statusNoSuchFile = 2
	statusDenied     = 3
	statusFailure    = 4
)

type account struct {
	key  ssh.PublicKey
	root string
	// home non vide : compte non enfermé, REALPATH « . » rend ce dossier
	// personnel (un compte Unix ordinaire) au lieu de « / ».
	home string
}

// Server est un serveur SFTP qui écoute sur la boucle locale.
type Server struct {
	// Addr est « 127.0.0.1:port ».
	Addr     string
	listener net.Listener
	mu       sync.Mutex
	host     ssh.Signer
	accounts map[string]account
}

// Start lance le serveur ; il s'arrête avec le test.
func Start(t testing.TB) *Server {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &Server{Addr: listener.Addr().String(), listener: listener, accounts: map[string]account{}}
	server.RotateHostKey(t)
	go server.accept()
	t.Cleanup(func() { _ = listener.Close() })
	return server
}

// RotateHostKey donne au serveur une autre clé d'hôte : les connexions
// suivantes la présentent, comme un hôte réinstallé, ou un autre à sa place.
func (s *Server) RotateHostKey(t testing.TB) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("host key signer: %v", err)
	}
	s.mu.Lock()
	s.host = signer
	s.mu.Unlock()
}

// HostKey rend la clé d'hôte que le serveur présente.
func (s *Server) HostKey() ssh.PublicKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.host.PublicKey()
}

// AddAccount ouvre un compte à la clé publique (une ligne « ssh-ed25519 AAAA… »),
// dont le dossier racine est root : il ne voit rien au-dessus.
func (s *Server) AddAccount(t testing.TB, user, publicLine, root string) {
	t.Helper()
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicLine))
	if err != nil {
		t.Fatalf("parse public key of %s: %v", user, err)
	}
	s.mu.Lock()
	s.accounts[user] = account{key: key, root: root}
	s.mu.Unlock()
}

// AddUnconfinedAccount ouvre un compte Unix ordinaire : sa racine est celle du
// serveur, il a un dossier personnel (home, un chemin absolu comme /home/a) et
// le serveur ne dit pas qu'il est enfermé. Les chemins relatifs se lisent
// depuis root.
func (s *Server) AddUnconfinedAccount(t testing.TB, user, publicLine, root, home string) {
	t.Helper()
	s.AddAccount(t, user, publicLine, root)
	s.mu.Lock()
	known := s.accounts[user]
	known.home = home
	s.accounts[user] = known
	s.mu.Unlock()
}

func (s *Server) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.serve(conn)
	}
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	s.mu.Lock()
	host := s.host
	s.mu.Unlock()
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			known, found := s.accounts[meta.User()]
			if !found || string(known.key.Marshal()) != string(key.Marshal()) {
				return nil, errors.New("key refused")
			}
			return &ssh.Permissions{Extensions: map[string]string{"root": known.root, "home": known.home}}, nil
		},
	}
	config.AddHostKey(host)
	sshConn, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		accepted, channelRequests, err := channel.Accept()
		if err != nil {
			return
		}
		go serveSession(accepted, channelRequests, sshConn.Permissions.Extensions["root"], sshConn.Permissions.Extensions["home"])
	}
}

func serveSession(channel ssh.Channel, requests <-chan *ssh.Request, root, home string) {
	defer channel.Close()
	for request := range requests {
		if request.Type != "subsystem" || !strings.HasSuffix(string(request.Payload), "sftp") {
			_ = request.Reply(false, nil)
			continue
		}
		_ = request.Reply(true, nil)
		serveSFTP(channel, root, home)
		return
	}
}

func serveSFTP(channel io.ReadWriter, root, home string) {
	jail, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer jail.Close()
	for {
		kind, payload, err := readPacket(channel)
		if err != nil {
			return
		}
		if kind != packetInit && len(payload) < 4 {
			return
		}
		switch kind {
		case packetInit:
			_ = writePacket(channel, packetVersion, binary.BigEndian.AppendUint32(nil, 3))
		case packetOpenDir:
			id := binary.BigEndian.Uint32(payload)
			path := stringAt(payload[4:])
			handle, code := openDirectory(jail, path)
			if code != statusOK {
				_ = writeStatus(channel, id, code)
				continue
			}
			_ = writePacket(channel, packetHandle, appendString(binary.BigEndian.AppendUint32(nil, id), handle))
		case packetRealPath:
			id := binary.BigEndian.Uint32(payload)
			resolved := "/"
			if home != "" && stringAt(payload[4:]) == "." {
				resolved = home
			}
			name := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, id), 1)
			name = appendString(appendString(name, resolved), resolved)
			_ = writePacket(channel, packetName, binary.BigEndian.AppendUint32(name, 0))
		case packetClose:
			_ = writeStatus(channel, binary.BigEndian.Uint32(payload), statusOK)
		default:
			return
		}
	}
}

// openDirectory ouvre le dossier sous la racine du compte : un chemin
// absolu se lit depuis sa racine, un « .. » qui en sortirait est refusé.
func openDirectory(jail *os.Root, path string) (string, uint32) {
	dir, err := jail.Open(strings.TrimLeft(path, "/"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", statusNoSuchFile
	case err != nil:
		return "", statusDenied
	}
	defer dir.Close()
	if info, err := dir.Stat(); err != nil || !info.IsDir() {
		return "", statusFailure
	}
	return "dir", statusOK
}

func writeStatus(w io.Writer, id, code uint32) error {
	payload := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, id), code)
	payload = appendString(appendString(payload, ""), "")
	return writePacket(w, packetStatus, payload)
}

func writePacket(w io.Writer, kind byte, payload []byte) error {
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+1)) // #nosec G115 -- des paquets de quelques octets, ceux des essais.
	_, err := w.Write(append(append(packet, kind), payload...))
	return err
}

func readPacket(r io.Reader) (byte, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length < 1 || length > 64<<10 {
		return 0, nil, errors.New("packet size")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return body[0], body[1:], nil
}

func appendString(buffer []byte, text string) []byte {
	return append(binary.BigEndian.AppendUint32(buffer, uint32(len(text))), text...) // #nosec G115 -- des chemins de quelques octets, ceux des essais.
}

func stringAt(buffer []byte) string {
	if len(buffer) < 4 {
		return ""
	}
	length := min(binary.BigEndian.Uint32(buffer), uint32(len(buffer)-4)) // #nosec G115 -- len(buffer) ≥ 4, vérifié au-dessus ; un paquet tient en 64 Kio.
	return string(buffer[4 : 4+length])
}
