package s3probe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// La signature AWS Signature V4 d'une requête S3 : la requête canonique, la
// chaîne à signer, la clé dérivée du jour. Les trois en-têtes signés suffisent
// à S3 ; le corps est signé par son empreinte.
const (
	signAlgorithm = "AWS4-HMAC-SHA256"
	signService   = "s3"
	signedHeaders = "host;x-amz-content-sha256;x-amz-date"
	amzDateLayout = "20060102T150405Z"
)

func (c Client) sign(request *http.Request, body []byte) {
	at := c.now().UTC()
	amzDate := at.Format(amzDateLayout)
	payloadHash := hexSHA256(body)
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	scope := amzDate[:8] + "/" + c.region + "/" + signService + "/aws4_request"
	canonical := strings.Join([]string{
		request.Method,
		request.URL.EscapedPath(),
		request.URL.RawQuery,
		"host:" + request.URL.Host + "\n" + "x-amz-content-sha256:" + payloadHash + "\n" + "x-amz-date:" + amzDate + "\n",
		signedHeaders,
		payloadHash,
	}, "\n")
	toSign := signAlgorithm + "\n" + amzDate + "\n" + scope + "\n" + hexSHA256([]byte(canonical))
	key := hmacSHA256([]byte("AWS4"+c.secretKey), amzDate[:8])
	for _, part := range []string{c.region, signService, "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	request.Header.Set("Authorization", signAlgorithm+" Credential="+c.accessKey+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

// encodePath encode chaque segment du chemin comme S3 l'attend : tout sauf
// les caractères non réservés, les barres gardées.
func encodePath(path string) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		segments[index] = encodeURI(segment)
	}
	return strings.Join(segments, "/")
}

// canonicalQuery trie les paramètres par nom et encode noms et valeurs ; un
// paramètre sans valeur s'écrit « nom= ». C'est aussi la requête envoyée :
// ce qui est signé est ce qui part.
func canonicalQuery(query url.Values) string {
	names := make([]string, 0, len(query))
	for name := range query {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		for _, value := range query[name] {
			parts = append(parts, encodeURI(name)+"="+encodeURI(value))
		}
	}
	return strings.Join(parts, "&")
}

func encodeURI(text string) string {
	var out strings.Builder
	for _, b := range []byte(text) {
		if isUnreserved(b) {
			out.WriteByte(b)
			continue
		}
		out.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{b})))
	}
	return out.String()
}

func isUnreserved(b byte) bool {
	return 'A' <= b && b <= 'Z' || 'a' <= b && b <= 'z' || '0' <= b && b <= '9' || b == '-' || b == '.' || b == '_' || b == '~'
}

func hexSHA256(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}
