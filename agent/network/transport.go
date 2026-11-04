package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"syscall"
	"time"

	"github.com/aws/amazon-ssm-agent/agent/appconfig"
	"github.com/aws/amazon-ssm-agent/agent/log"
)

// The address is the proxy's when a proxy is configured.
const connectFailedMsg = "Connect to %s failed, check this address is reachable (security group, proxy, firewall): %v"

// DialControl lets tests observe each connect attempt and its deadline; nil in production.
var DialControl func(ctx context.Context, network, address string, c syscall.RawConn) error

// WithDialTimeout bounds tr's connect by the caller's own client timeout. Go splits it across resolved
// addresses and http.Client.Timeout no longer bounds the dial, so an unreachable first address cannot use it all.
func WithDialTimeout(log log.T, tr *http.Transport, timeout time.Duration) *http.Transport {
	// KeepAlive pinned to http.DefaultTransport's 30s so a Go upgrade cannot change it.
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, ControlContext: DialControl}
	tr.DialContext = LogFailedConnects(log, d.DialContext)
	return tr
}

// LogFailedConnects wraps dial so each address that fails to connect is logged; the dial may still
// succeed on the next address. A canceled dial is the losing side of Go's IPv4/IPv6 race, not a failure.
func LogFailedConnects(log log.T, dial func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{ConnectDone: func(_, address string, err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Debugf(connectFailedMsg, address, err)
			}
		}})
		return dial(ctx, network, addr)
	}
}

func GetDefaultTransport(log log.T, appConfig appconfig.SsmagentConfig) *http.Transport {
	result := http.DefaultTransport.(*http.Transport).Clone()
	result.TLSClientConfig = GetDefaultTLSConfig(log, appConfig)
	return result
}

func DisableHTTPDowngrade(req *http.Request, via []*http.Request) error {
	//Go's http.DefaultClient allows 10 redirects before returning an error.
	if len(via) >= 10 {
		return fmt.Errorf("stopped after 10 redirects")
	}

	//Send an error on HTTP redirect attempt
	if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		lastHop := via[len(via)-1].URL
		return fmt.Errorf("redirected from secure URL %s to insecure URL %s", lastHop, req.URL)
	}
	return nil
}
