package rexstream

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// EnvServer names the variable Rex sets in its terminals to the server's
// address, such as unix:///path/to/server.sock (percent-encoded).
const EnvServer = "REX_SERVER"

// hostForUnix is the Host header sent over a unix socket; Rex accepts any.
const hostForUnix = "localhost"

// Address is where a Rex server listens.
type Address struct {
	Network string // "unix" (the local server) or "tcp"
	Address string // the socket path, or host:port
	Host    string // the HTTP Host header
}

// ParseAddress reads a server address as Rex writes it: unix:///path, a bare
// absolute socket path, or ws://host:port for a server on TCP.
func ParseAddress(s string) (Address, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Address{}, errors.New("empty rex server address")
	}
	if strings.HasPrefix(s, "/") {
		return Address{Network: "unix", Address: s, Host: hostForUnix}, nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return Address{}, fmt.Errorf("rex server address: %w", err)
	}
	switch u.Scheme {
	case "unix":
		path := u.Path
		if path == "" {
			path = u.Opaque
		}
		if path == "" {
			return Address{}, fmt.Errorf("rex server address %q has no socket path", s)
		}
		return Address{Network: "unix", Address: path, Host: hostForUnix}, nil
	case "ws", "http":
		if u.Host == "" {
			return Address{}, fmt.Errorf("rex server address %q has no host", s)
		}
		return Address{Network: "tcp", Address: u.Host, Host: u.Host}, nil
	default:
		return Address{}, fmt.Errorf("rex server address %q: unsupported scheme %q", s, u.Scheme)
	}
}

// AddressFromEnv reads REX_SERVER. Outside a Rex terminal it is unset; then
// the caller asks `rex server status --json` once for its endpoint.
func AddressFromEnv() (Address, error) {
	v := os.Getenv(EnvServer)
	if v == "" {
		return Address{}, fmt.Errorf("%s is not set", EnvServer)
	}
	return ParseAddress(v)
}
