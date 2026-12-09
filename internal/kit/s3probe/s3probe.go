// Package s3probe parle à un stockage S3 juste assez pour éprouver ce que des
// identifiants permettent : écrire, effacer, relire et effacer une version
// d'un objet, lister les versions, les objets ou les dossiers sous un préfixe. Chaque
// requête est signée en AWS Signature V4, en chemin (« /<seau>/<clé> »). Le
// client ne rend que le statut HTTP : le corps d'une réponse est un texte du
// fournisseur, non fiable, qui n'entre dans aucun verdict. Rien n'est
// journalisé : l'en-tête Authorization porte la clé d'accès.
package s3probe

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- Content-MD5 d'S3, voir Put.
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
)

// RequestTimeout borne chaque requête.
const RequestTimeout = 30 * time.Second

// maxListingBytes borne la liste des versions lue.
const maxListingBytes = 1 << 20

// Client parle à un seau avec une paire d'identifiants.
type Client struct {
	endpoint  *url.URL
	bucket    string
	region    string
	accessKey string
	secretKey string
	http      *http.Client
	now       func() time.Time
}

// New rend un client vers le seau ; endpoint est l'adresse déjà jugée
// (agentwire.ParseS3Endpoint : https, ou http vers la boucle locale seule).
func New(endpoint *url.URL, bucket, region, accessKey, secretKey string) Client {
	return Client{
		endpoint: endpoint, bucket: bucket, region: region, accessKey: accessKey, secretKey: secretKey,
		http: egress.Client(RequestTimeout, egress.Options{AllowPrivate: true}), now: time.Now,
	}
}

// Put écrit l'objet. Content-MD5 accompagne le corps : un seau à rétention
// (Object Lock) refuse une écriture sans lui.
func (c Client) Put(ctx context.Context, key string, body []byte) (int, error) {
	return c.status(ctx, http.MethodPut, key, nil, body)
}

// Delete efface l'objet (sur un seau à versions : pose un marqueur) ; avec un
// identifiant de version, efface cette version.
func (c Client) Delete(ctx context.Context, key, versionID string) (int, error) {
	return c.status(ctx, http.MethodDelete, key, versionQuery(versionID), nil)
}

// Head relit l'en-tête de l'objet, ou de l'une de ses versions.
func (c Client) Head(ctx context.Context, key, versionID string) (int, error) {
	return c.status(ctx, http.MethodHead, key, versionQuery(versionID), nil)
}

// ListObjects liste au plus un objet sous le préfixe ; seul le statut compte.
func (c Client) ListObjects(ctx context.Context, prefix string) (int, error) {
	return c.status(ctx, http.MethodGet, "", url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {"1"}}, nil)
}

// Version est une version d'objet que la liste rend : jamais un marqueur
// d'effacement.
type Version struct {
	Key string `xml:"Key"`
	ID  string `xml:"VersionId"`
}

// ListVersions rend les versions des objets sous le préfixe, et le statut.
// Une réponse 200 qui ne se lit pas rend une erreur.
func (c Client) ListVersions(ctx context.Context, prefix string) ([]Version, int, error) {
	var listing struct {
		Versions []Version `xml:"Version"`
	}
	status, err := c.list(ctx, url.Values{"versions": {""}, "prefix": {prefix}}, &listing)
	return listing.Versions, status, err
}

// ListFolders rend les « dossiers » juste sous le préfixe (qui finit par
// « / »), chacun avec sa barre finale, et le statut : les dépôts d'une
// destination, un par machine. Au plus une page : une destination n'a pas
// mille machines.
func (c Client) ListFolders(ctx context.Context, prefix string) ([]string, int, error) {
	var listing struct {
		Folders []string `xml:"CommonPrefixes>Prefix"`
	}
	status, err := c.list(ctx, url.Values{"list-type": {"2"}, "prefix": {prefix}, "delimiter": {"/"}}, &listing)
	return listing.Folders, status, err
}

// list joue une liste du seau et lit sa réponse XML, bornée, dans listing.
func (c Client) list(ctx context.Context, query url.Values, listing any) (int, error) {
	response, err := c.do(ctx, http.MethodGet, "", query, nil)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, nil
	}
	content, err := fsx.ReadLimited(response.Body, maxListingBytes)
	if err != nil {
		return response.StatusCode, err
	}
	return response.StatusCode, xml.Unmarshal(content, listing)
}

func versionQuery(versionID string) url.Values {
	if versionID == "" {
		return nil
	}
	return url.Values{"versionId": {versionID}}
}

// status joue la requête et rend son statut, le corps jeté.
func (c Client) status(ctx context.Context, method, key string, query url.Values, body []byte) (int, error) {
	response, err := c.do(ctx, method, key, query, body)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxListingBytes))
	return response.StatusCode, nil
}

func (c Client) do(ctx context.Context, method, key string, query url.Values, body []byte) (*http.Response, error) {
	path := "/" + c.bucket + "/"
	if key != "" {
		path += key
	}
	target := *c.endpoint
	target.Path, target.RawPath, target.RawQuery = path, encodePath(path), canonicalQuery(query)
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body == nil {
		request.Body, request.ContentLength = http.NoBody, 0
	} else {
		sum := md5.Sum(body) // #nosec G401 -- Content-MD5 est le contrôle d'intégrité que S3 exige, pas une empreinte de sécurité.
		request.Header.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
	}
	c.sign(request, body)
	return c.http.Do(request)
}
