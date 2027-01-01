package standin

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// A new connection for each call: the proxy must not lose the first byte that
// comes after its answer.
func TestProxyKeepsEveryByte(t *testing.T) {
	t.Parallel()
	service, err := newTMDB(t.Context(), listenOn("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := service.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	proxy, err := url.Parse(service.Proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	authorities := x509.NewCertPool()
	authorities.AppendCertsFromPEM(service.Authority)
	failures := make(chan error)
	const workers, calls = 16, 60
	for range workers {
		go func() {
			client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
				Proxy: http.ProxyURL(proxy), DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: authorities, MinVersion: tls.VersionTLS12},
			}}
			var failure error
			for range calls {
				if response, err := client.Get("https://" + tmdbHost + "/3/movie/1"); err != nil {
					failure = err
				} else if err := response.Body.Close(); err != nil || response.StatusCode != http.StatusOK {
					failure = fmt.Errorf("status %d (%w)", response.StatusCode, err)
				}
			}
			failures <- failure
		}()
	}
	for range workers {
		if err := <-failures; err != nil {
			t.Error(err)
		}
	}
}
