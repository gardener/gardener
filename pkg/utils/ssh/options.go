// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package ssh

import (
	"context"
	"crypto/rsa"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

// Config contains configuration for connecting to remote hosts.
type Config struct {
	// ClientConfig is the standard SSH client config.
	ssh.ClientConfig

	// DialContext is used for opening TCP connections to the remote host. Defaults to a net.Dialer with 30s timeout.
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// DefaultConfig is the default SSH client Config used by Dial. It does not set a HostKeyCallback, so callers must pin the
// expected host key via WithHostKey or opt into trust-on-first-use via WithKnownHostFallback. Otherwise, Dial fails.
func DefaultConfig() *Config {
	return &Config{
		ClientConfig: ssh.ClientConfig{
			Timeout: 30 * time.Second,
		},
		DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
	}
}

// Option is an option that can be passed to Dial for customizing the client Config.
type Option func(opts *Config) error

// WithUser configures the login user.
func WithUser(user string) Option {
	return func(opts *Config) error {
		opts.User = user
		return nil
	}
}

// WithPrivateKey configures the client to authenticate using the given RSA private key.
func WithPrivateKey(key *rsa.PrivateKey) Option {
	return func(opts *Config) error {
		signer, err := ssh.NewSignerFromKey(key)
		if err != nil {
			return err
		}
		opts.Auth = append(opts.Auth, ssh.PublicKeys(signer))
		return nil
	}
}

// WithPrivateKeyBytes configures the client to authenticate using the given PEM encoded private key.
func WithPrivateKeyBytes(key []byte) Option {
	return func(opts *Config) error {
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return err
		}
		opts.Auth = append(opts.Auth, ssh.PublicKeys(signer))
		return nil
	}
}

// WithProxyConnection configures the client to open the new TCP connection to the remote host via another open SSH
// connection.
func WithProxyConnection(conn *Connection) Option {
	return func(opts *Config) error {
		opts.DialContext = conn.DialContext
		return nil
	}
}

// WithHostKey pins the expected host public key given in OpenSSH `authorized_keys` format. It overrides the default
// trust-on-first-use host key callback, so the connection fails if the remote host presents a different key.
func WithHostKey(publicKey []byte) Option {
	return func(opts *Config) error {
		key, _, _, _, err := ssh.ParseAuthorizedKey(publicKey)
		if err != nil {
			return err
		}
		opts.HostKeyCallback = ssh.FixedHostKey(key)
		// Restrict the advertised host key algorithms to the pinned key's type. Otherwise, the client would offer its
		// full default preference (e.g., `ssh-ed25519` before `ssh-rsa`) and the server would present a different host
		// key than the pinned one, making ssh.FixedHostKey fail. For `ssh-rsa` keys, the SHA-2 signature variants must
		// be advertised explicitly because the client sends the list verbatim and modern servers reject SHA-1.
		opts.HostKeyAlgorithms = hostKeyAlgorithmsForKeyType(key.Type())
		return nil
	}
}

// hostKeyAlgorithmsForKeyType returns the host key signature algorithms to advertise for the given public key type, in
// order of preference. It mirrors golang.org/x/crypto/ssh's unexported algorithmsForKeyFormat.
func hostKeyAlgorithmsForKeyType(keyType string) []string {
	if keyType == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSA}
	}
	return []string{keyType}
}
