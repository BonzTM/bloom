package standin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

// TMDBToken has the form of a TMDB token. It is not one.
const TMDBToken = "eyJhbGciOiJub25lIn0.c3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4.c3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4" //nolint:gosec // Made up.

const tmdbHost = "api.themoviedb.org"

// TMDB answers for the metadata service. Bloom has no setting for that address,
// so it reaches the stand-in as it reaches the real service behind a company
// proxy: HTTPS_PROXY names Proxy, and SSL_CERT_FILE holds Authority. The proxy
// refuses each other address, so no call leaves the machine.
type TMDB struct {
	*Server
	Proxy     *Server
	Authority []byte
}

// NewTMDB starts the service and its proxy. It knows every number as a title.
func NewTMDB(ctx context.Context, host string) (*TMDB, error) {
	certificate, authority, err := selfSigned(tmdbHost)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /3/authentication", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"success": true, "status_code": 1, "status_message": "Success."})
	})
	mux.HandleFunc("GET /3/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, numberErr := strconv.Atoi(id); numberErr != nil {
			writeJSON(w, anything(id)) // "popular" and "upcoming" are lists.
			return
		}
		writeJSON(w, Object{"id": json.Number(id), "title": "Title " + id, "release_date": "2020-01-01"})
	})
	mux.HandleFunc("GET /3/tv/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, numberErr := strconv.Atoi(id); numberErr != nil {
			writeJSON(w, anything(id))
			return
		}
		season := func(number int) Object {
			return Object{"season_number": number, "name": fmt.Sprint("Season ", number), "episode_count": 2, "air_date": "2020-01-01"}
		}
		writeJSON(w, Object{
			"id": json.Number(id), "name": "Title " + id, "first_air_date": "2020-01-01", "seasons": []Object{season(1), season(2)},
		})
	})
	mux.HandleFunc("GET /3/", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, anything(path.Base(r.URL.Path))) })
	t := &TMDB{Authority: authority}
	if t.Server, err = serve(ctx, host, mux, certificate); err != nil {
		return nil, err
	}
	if t.Proxy, err = serve(ctx, host, http.HandlerFunc(t.connect)); err != nil {
		return nil, errors.Join(err, t.Server.Close())
	}
	return t, nil
}

// anything answers for the rest: an empty list, and a studio, person or
// collection with this number and nothing else.
func anything(id string) Object {
	number, err := strconv.Atoi(id)
	if err != nil {
		number = 1
	}
	return Object{
		"page": 1, "total_pages": 1, "total_results": 0, "results": []Object{}, "genres": []Object{}, "parts": []Object{},
		"dates": Object{"minimum": "2020-01-01", "maximum": "2020-02-01"}, "id": number, "name": "Name " + id,
	}
}

// Close stops the service and the proxy.
func (t *TMDB) Close() error { return errors.Join(t.Proxy.Close(), t.Server.Close()) }

// connect is the one method that a proxy for HTTPS needs.
func (t *TMDB) connect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect || r.Host != tmdbHost+":443" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	upstream, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", strings.TrimPrefix(t.URL, "https://"))
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusOK)
	client, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	go pipe(upstream, client)
	go pipe(client, upstream)
}

// pipe copies until one side ends, then ends both.
func pipe(to, from net.Conn) {
	_, _ = io.Copy(to, from) //nolint:errcheck // An end and a break both end the tunnel.
	_ = to.Close()
	_ = from.Close()
}

func selfSigned(host string) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("make a key: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{host}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("make a certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
