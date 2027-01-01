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
	"strings"
	"time"
)

// TMDBToken has the form of a TMDB token. It is not one.
const TMDBToken = "eyJhbGciOiJub25lIn0.c3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4.c3RhbmQtaW4tc3RhbmQtaW4tc3RhbmQtaW4" //nolint:gosec // Made up.

// The stand-in answers for the service of the ratings too, behind the same proxy.
const (
	tmdbHost = "api.themoviedb.org"
	omdbHost = "www.omdbapi.com"
)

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
	return newTMDB(ctx, func(ctx context.Context, handler http.Handler, certificates ...tls.Certificate) (*Server, error) {
		return serve(ctx, host, handler, certificates...)
	})
}

// starter starts one server. Only a test starts one on loopback.
type starter func(ctx context.Context, handler http.Handler, certificates ...tls.Certificate) (*Server, error)

func listenOn(host string) starter {
	return func(ctx context.Context, handler http.Handler, certificates ...tls.Certificate) (*Server, error) {
		return listen(ctx, host, handler, certificates...)
	}
}

func newTMDB(ctx context.Context, start starter) (*TMDB, error) {
	certificate, authority, err := selfSigned(tmdbHost, omdbHost)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /3/authentication", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{"success": true, "status_code": 1, "status_message": "Success."})
	})
	mux.HandleFunc("GET /3/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !isNumber(id) { // A list, such as the popular ones.
			answerAnything(w, r)
			return
		}
		writeJSON(w, Object{"id": json.Number(id), "title": "Title " + id, "release_date": "2020-01-01"})
	})
	mux.HandleFunc("GET /3/tv/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !isNumber(id) { // A list, such as the popular ones.
			answerAnything(w, r)
			return
		}
		season := func(number int) Object {
			return Object{"season_number": number, "name": fmt.Sprint("Season ", number), "episode_count": 2, "air_date": "2020-01-01"}
		}
		writeJSON(w, Object{
			"id": json.Number(id), "name": "Title " + id, "first_air_date": "2020-01-01", "seasons": []Object{season(1), season(2)},
		})
	})
	mux.HandleFunc("GET /3/", answerAnything)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, Object{"Response": "True", "Title": "Title", "imdbID": r.URL.Query().Get("i"), "imdbRating": "8.0", "imdbVotes": "1,000", "Ratings": []Object{}})
	})
	t := &TMDB{Authority: authority}
	if t.Server, err = start(ctx, mux, certificate); err != nil {
		return nil, err
	}
	if t.Proxy, err = start(ctx, http.HandlerFunc(t.connect)); err != nil {
		return nil, errors.Join(err, t.Server.Close())
	}
	return t, nil
}

func isNumber(id string) bool { return id != "" && strings.Trim(id, "0123456789") == "" }

// answerAnything serves each list and each named thing with one answer that has
// the fields of all of them: one title, one genre, and the number that was asked for.
func answerAnything(w http.ResponseWriter, r *http.Request) {
	page, id := r.URL.Query().Get("page"), r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if page == "" {
		page = "1"
	}
	if !isNumber(id) {
		id = "1"
	}
	writeJSON(w, Object{
		"page": json.Number(page), "total_pages": 1, "total_results": 1, "id": json.Number(id), "name": "Name " + id,
		"dates": Object{"minimum": "2020-01-01", "maximum": "2020-02-01"}, "genres": []Object{{"id": 28, "name": "Genre"}}, "parts": []Object{},
		"results": []Object{{
			"id": 1001, "media_type": "movie", "title": "Title 1001", "name": "Title 1001",
			"release_date": "2020-01-01", "first_air_date": "2020-01-01",
		}},
	})
}

// Close stops the service and the proxy.
func (t *TMDB) Close() error { return errors.Join(t.Proxy.Close(), t.Server.Close()) }

// connect is the one method that a proxy for HTTPS needs.
func (t *TMDB) connect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect || (r.Host != tmdbHost+":443" && r.Host != omdbHost+":443") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	upstream, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", strings.TrimPrefix(t.URL, "https://"))
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusOK)
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	// The client can already have sent more, and the server has read it.
	go pipe(upstream, client, buffered)
	go pipe(client, upstream, upstream)
}

// pipe copies what comes from one side until either ends, then ends both.
func pipe(to, from net.Conn, source io.Reader) {
	_, _ = io.Copy(to, source) //nolint:errcheck // An end and a break both end the tunnel.
	_ = to.Close()
	_ = from.Close()
}

func selfSigned(hosts ...string) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("make a key: %w", err)
	}
	var addresses []net.IP
	for _, host := range hosts {
		if address := net.ParseIP(host); address != nil {
			addresses = append(addresses, address)
		}
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: hosts, IPAddresses: addresses, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("make a certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
