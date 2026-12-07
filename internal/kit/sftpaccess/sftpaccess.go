// Package sftpaccess donne à une machine source de quoi se présenter chez un
// serveur SFTP loué : tirer SA clé SSH, voir la clé de l'hôte pour l'épingler,
// se connecter à l'hôte épinglé seul, et lister un dossier pour éprouver qu'un
// compte ne voit pas celui d'un autre. Rien n'y lit un fichier d'état : les
// octets entrent et sortent, l'appelant les garde en 0600. Le texte d'un
// serveur (message d'un statut SFTP, bannière) est non fiable : il n'est jamais
// rendu, seuls un code fermé et des erreurs sans lui sortent d'ici.
package sftpaccess

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// DefaultPort est le port d'un serveur SFTP quand l'adresse n'en dit pas.
const DefaultPort = 22

// DialTimeout borne la poignée de main SSH.
const DialTimeout = 30 * time.Second

var (
	// ErrHostKeyChanged : l'hôte présente une autre clé que celle épinglée.
	ErrHostKeyChanged = errors.New("sftp host key differs from the pinned one")
	// ErrKeyRefused : l'hôte n'accepte pas la clé de ce compte.
	ErrKeyRefused = errors.New("sftp server refused the key")
	// ErrProtocol : le serveur ne parle pas SFTP comme on l'attend.
	ErrProtocol = errors.New("sftp protocol error")

	errHostKeySeen = errors.New("host key seen")
)

// NewKey tire une paire ed25519 : la clé privée au format OpenSSH (un fichier
// 0600 de l'appelant) et la ligne publique à poser chez le fournisseur
// (« ssh-ed25519 AAAA… », sans commentaire).
func NewKey() (privatePEM []byte, publicLine string, err error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("generate ssh key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return nil, "", fmt.Errorf("encode ssh private key: %w", err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, "", fmt.Errorf("encode ssh public key: %w", err)
	}
	return pem.EncodeToMemory(block), PublicLine(key), nil
}

// PublicLineOf rend la ligne publique d'une clé privée déjà tirée.
func PublicLineOf(privatePEM []byte) (string, error) {
	signer, err := ssh.ParsePrivateKey(privatePEM)
	if err != nil {
		return "", fmt.Errorf("parse ssh private key: %w", err)
	}
	return PublicLine(signer.PublicKey()), nil
}

// PublicLine rend la ligne publique d'une clé : « ssh-ed25519 AAAA… ».
func PublicLine(key ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// Fingerprint rend l'empreinte d'une clé d'hôte, « SHA256:… », celle que
// ssh-keygen -l montre.
func Fingerprint(key ssh.PublicKey) string { return ssh.FingerprintSHA256(key) }

// KnownHostsLine rend la ligne known_hosts qui épingle la clé d'un hôte
// (« hôte[:port] ») : ssh, lancé par restic, ne se fie qu'à elle.
func KnownHostsLine(address string, key ssh.PublicKey) string {
	return knownhosts.Line([]string{knownhosts.Normalize(withPort(address))}, key)
}

// ParseKnownHosts relit la clé d'un fichier known_hosts qui n'a qu'une ligne.
func ParseKnownHosts(content []byte) (ssh.PublicKey, error) {
	_, _, key, _, _, err := ssh.ParseKnownHosts(content)
	if err != nil {
		return nil, fmt.Errorf("parse known hosts: %w", err)
	}
	return key, nil
}

// ScanHostKey se connecte, lit la clé que l'hôte présente et referme avant
// toute authentification : rien de secret n'est envoyé à un hôte pas encore
// épinglé.
func ScanHostKey(ctx context.Context, address string) (ssh.PublicKey, error) {
	var seen ssh.PublicKey
	config := &ssh.ClientConfig{
		User: brand.ID + "-hostkey-scan",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = key
			return errHostKeySeen
		},
		Timeout: DialTimeout,
	}
	client, err := connect(ctx, address, config)
	if client != nil {
		_ = client.Close()
	}
	if seen == nil {
		return nil, fmt.Errorf("scan sftp host key: %w", err)
	}
	return seen, nil
}

// Client est une connexion SSH à l'hôte épinglé, avec la clé de la machine.
type Client struct {
	ssh *ssh.Client
}

// Dial se connecte au compte avec la clé privée, à l'hôte épinglé seul.
func Dial(ctx context.Context, address, user string, privatePEM []byte, pinned ssh.PublicKey) (*Client, error) {
	signer, err := ssh.ParsePrivateKey(privatePEM)
	if err != nil {
		return nil, fmt.Errorf("parse ssh private key: %w", err)
	}
	changed := false
	config := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if !samePublicKey(key, pinned) {
				changed = true
				return ErrHostKeyChanged
			}
			return nil
		},
		Timeout: DialTimeout,
	}
	client, err := connect(ctx, address, config)
	switch {
	case changed:
		return nil, ErrHostKeyChanged
	case err != nil && strings.Contains(err.Error(), "unable to authenticate"):
		return nil, ErrKeyRefused
	case err != nil:
		return nil, fmt.Errorf("connect to sftp server: %w", err)
	}
	return &Client{ssh: client}, nil
}

func samePublicKey(a, b ssh.PublicKey) bool {
	return a != nil && b != nil && string(a.Marshal()) == string(b.Marshal())
}

// withPort ajoute le port par défaut à une adresse « hôte » sans port.
func withPort(address string) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	return net.JoinHostPort(address, strconv.Itoa(DefaultPort))
}

// connect ouvre la connexion TCP puis la poignée de main SSH, bornées par ctx.
func connect(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	address = withPort(address)
	conn, err := (&net.Dialer{Timeout: DialTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("dial sftp server: %w", err)
	}
	deadline := time.Now().Add(DialTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	_ = conn.SetDeadline(deadline)
	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sshConn, channels, requests), nil
}

// Close referme la connexion.
func (c *Client) Close() error { return c.ssh.Close() }

// ListStatus est ce que le serveur répond à l'ouverture d'un dossier : un code
// fermé, jamais son texte.
type ListStatus int

const (
	// ListAllowed : le dossier s'ouvre, le compte le voit.
	ListAllowed ListStatus = iota
	// ListMissing : le serveur ne connaît pas ce chemin pour ce compte. Ce
	// n'est un refus que si l'enfermement est prouvé (Confined).
	ListMissing
	// ListDenied : le serveur refuse le dossier à ce compte.
	ListDenied
	// ListOther : un autre statut ; rien n'est conclu.
	ListOther
)

// Les types et les codes de paquets SFTP (version 3) dont on a besoin.
const (
	sftpInit     = 1
	sftpVersion  = 2
	sftpClose    = 4
	sftpOpenDir  = 11
	sftpRealPath = 16
	sftpStatus   = 101
	sftpHandle   = 102
	sftpName     = 104

	statusNoSuchFile       = 2
	statusPermissionDenied = 3

	maxPacketBytes = 64 << 10
)

// startSFTP ouvre le sous-système SFTP et fait la poignée de version ; close
// referme la session.
func (c *Client) startSFTP() (in io.Writer, out io.Reader, closeSession func(), err error) {
	session, err := c.ssh.NewSession()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open ssh session: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, nil, fmt.Errorf("sftp stdin: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, nil, fmt.Errorf("sftp stdout: %w", err)
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		_ = session.Close()
		return nil, nil, nil, fmt.Errorf("request sftp subsystem: %w", err)
	}
	if err := writePacket(stdin, sftpInit, binary.BigEndian.AppendUint32(nil, 3)); err != nil {
		_ = session.Close()
		return nil, nil, nil, err
	}
	if kind, _, err := readPacket(stdout); err != nil || kind != sftpVersion {
		_ = session.Close()
		return nil, nil, nil, errors.Join(ErrProtocol, err)
	}
	return stdin, stdout, func() { _ = session.Close() }, nil
}

// Confined dit si le compte est enfermé dans son dossier : le serveur rend
// « / » pour « . » (SSH_FXP_REALPATH). Un compte Unix ordinaire rend son
// dossier personnel : rien n'est prouvé, et un chemin « inconnu » de lui ne
// dit pas qu'un autre dossier lui est refusé.
func (c *Client) Confined() (bool, error) {
	in, out, closeSession, err := c.startSFTP()
	if err != nil {
		return false, err
	}
	defer closeSession()
	request := appendString(binary.BigEndian.AppendUint32(nil, 1), ".")
	if err := writePacket(in, sftpRealPath, request); err != nil {
		return false, err
	}
	kind, payload, err := readPacket(out)
	if err != nil || len(payload) < 4 || binary.BigEndian.Uint32(payload) != 1 {
		return false, errors.Join(ErrProtocol, err)
	}
	if kind != sftpName || len(payload) < 8 || binary.BigEndian.Uint32(payload[4:]) != 1 {
		return false, nil
	}
	resolved, ok := readString(payload[8:])
	return ok && resolved == "/", nil
}

// OpenDir ouvre chaque dossier pour dire si le compte le voit, sans rien lire
// ni écrire : un statut par chemin, dans l'ordre.
func (c *Client) OpenDir(paths []string) ([]ListStatus, error) {
	in, out, closeSession, err := c.startSFTP()
	if err != nil {
		return nil, err
	}
	defer closeSession()
	statuses := make([]ListStatus, 0, len(paths))
	for index, path := range paths {
		status, err := openOne(in, out, uint32(index+1), path)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

func openOne(in io.Writer, out io.Reader, id uint32, path string) (ListStatus, error) {
	request := appendString(binary.BigEndian.AppendUint32(nil, id), path)
	if err := writePacket(in, sftpOpenDir, request); err != nil {
		return ListOther, err
	}
	kind, payload, err := readPacket(out)
	if err != nil || len(payload) < 4 || binary.BigEndian.Uint32(payload) != id {
		return ListOther, errors.Join(ErrProtocol, err)
	}
	switch kind {
	case sftpHandle:
		handle, ok := readString(payload[4:])
		if !ok {
			return ListOther, ErrProtocol
		}
		// Le dossier est refermé ; la réponse du CLOSE se lit pour garder les paquets alignés.
		closeRequest := appendString(binary.BigEndian.AppendUint32(nil, id), handle)
		if err := writePacket(in, sftpClose, closeRequest); err != nil {
			return ListOther, err
		}
		if _, _, err := readPacket(out); err != nil {
			return ListOther, err
		}
		return ListAllowed, nil
	case sftpStatus:
		if len(payload) < 8 {
			return ListOther, ErrProtocol
		}
		switch binary.BigEndian.Uint32(payload[4:]) {
		case statusNoSuchFile:
			return ListMissing, nil
		case statusPermissionDenied:
			return ListDenied, nil
		}
	}
	return ListOther, nil
}

func writePacket(w io.Writer, kind byte, payload []byte) error {
	if len(payload) >= maxPacketBytes {
		return ErrProtocol
	}
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+1)) // #nosec G115 -- borné juste au-dessus par maxPacketBytes.
	packet = append(append(packet, kind), payload...)
	if _, err := w.Write(packet); err != nil {
		return fmt.Errorf("write sftp packet: %w", err)
	}
	return nil
}

func readPacket(r io.Reader) (byte, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read sftp packet: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if length < 1 || length > maxPacketBytes {
		return 0, nil, ErrProtocol
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, fmt.Errorf("read sftp packet: %w", err)
	}
	return body[0], body[1:], nil
}

func appendString(buffer []byte, text string) []byte {
	return append(binary.BigEndian.AppendUint32(buffer, uint32(len(text))), text...) // #nosec G115 -- un chemin de dépôt ou une poignée, bornés par writePacket (64 Kio).
}

func readString(buffer []byte) (string, bool) {
	if len(buffer) < 4 {
		return "", false
	}
	length := binary.BigEndian.Uint32(buffer)
	if uint64(length) > uint64(len(buffer)-4) { // #nosec G115 -- len(buffer) ≥ 4, vérifié au-dessus.
		return "", false
	}
	return string(buffer[4 : 4+length]), true
}
