package standin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// IdentityClient is the client identifier and secret of Bloom at the identity provider.
const IdentityClient = "bloom-runtime-check"

// Identity is a single sign-on provider that signs everybody in as one person. It
// listens on loopback, the only place where Bloom accepts one without TLS.
type Identity struct {
	*Server

	key    ed25519.PrivateKey
	mu     sync.Mutex
	nonces map[string]string
}

// NewIdentity starts the provider.
func NewIdentity(ctx context.Context) (*Identity, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("make a signing key: %w", err)
	}
	p := &Identity{key: key, nonces: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, Object{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"EdDSA"}, "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		public, _ := key.Public().(ed25519.PublicKey) //nolint:errcheck // An ed25519 key has no other kind.
		writeJSON(w, Object{"keys": []Object{{"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "use": "sig", "kid": "1", "x": encode(public)}}})
	})
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.Server, err = listen(ctx, "127.0.0.1", mux)
	return p, err
}

// authorize sends the browser back at once, as for a person who is signed in.
func (p *Identity) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	p.mu.Lock()
	code := fmt.Sprint("code-", len(p.nonces)+1)
	p.nonces[code] = query.Get("nonce")
	p.mu.Unlock()
	back := query.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {query.Get("state")}}.Encode()
	http.Redirect(w, r, back, http.StatusFound) //nolint:gosec // A stand-in, and only Bloom under test calls it.
}

func (p *Identity) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	nonce, known := p.nonces[r.FormValue("code")]
	p.mu.Unlock()
	if !known {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	now := time.Now()
	token, err := p.sign(Object{
		"iss": p.URL, "aud": IdentityClient, "sub": "person-1", "preferred_username": "single-sign-on", "nonce": nonce,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, Object{"access_token": "not-used", "token_type": "Bearer", "expires_in": 3600, "id_token": token})
}

func (p *Identity) sign(claims Object) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encode the claims: %w", err)
	}
	text := encode([]byte(`{"alg":"EdDSA","kid":"1","typ":"JWT"}`)) + "." + encode(payload)
	return text + "." + encode(ed25519.Sign(p.key, []byte(text))), nil
}

func encode(value []byte) string { return base64.RawURLEncoding.EncodeToString(value) }
