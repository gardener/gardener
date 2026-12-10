// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package ssh_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"net"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/ssh"

	sshutils "github.com/gardener/gardener/pkg/utils/ssh"
)

var _ = Describe("Options", func() {
	Describe("#WithHostKey", func() {
		var (
			config    *sshutils.Config
			publicKey ssh.PublicKey
			authKey   []byte
		)

		BeforeEach(func() {
			config = sshutils.DefaultConfig()

			privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			Expect(err).NotTo(HaveOccurred())
			publicKey, err = ssh.NewPublicKey(&privateKey.PublicKey)
			Expect(err).NotTo(HaveOccurred())
			authKey = ssh.MarshalAuthorizedKey(publicKey)
		})

		It("should accept the pinned host key", func() {
			Expect(sshutils.WithHostKey(authKey)(config)).To(Succeed())
			Expect(config.HostKeyCallback("host:22", &net.IPAddr{}, publicKey)).To(Succeed())
		})

		It("should reject a different host key", func() {
			otherPrivateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			Expect(err).NotTo(HaveOccurred())
			otherPublicKey, err := ssh.NewPublicKey(&otherPrivateKey.PublicKey)
			Expect(err).NotTo(HaveOccurred())

			Expect(sshutils.WithHostKey(authKey)(config)).To(Succeed())
			Expect(config.HostKeyCallback("host:22", &net.IPAddr{}, otherPublicKey)).To(MatchError(ContainSubstring("host key mismatch")))
		})

		It("should restrict the host key algorithms to the pinned key's type", func() {
			Expect(sshutils.WithHostKey(authKey)(config)).To(Succeed())
			Expect(config.HostKeyAlgorithms).To(Equal([]string{"rsa-sha2-256", "rsa-sha2-512", "ssh-rsa"}))
		})

		It("should fail for a malformed public key", func() {
			Expect(sshutils.WithHostKey([]byte("not-a-valid-key"))(config)).To(HaveOccurred())
		})

		It("should negotiate the pinned key against a server offering multiple host key types", func(ctx SpecContext) {
			// Mirrors the real server, which offers an ed25519 host key (higher default client preference) in addition
			// to the pinned RSA key. Without restricting the host key algorithms, the client would select ed25519 and
			// the pinned RSA key would never be presented.
			rsaSigner, rsaAuthKey := hostKeySigner()
			serverConfig := &ssh.ServerConfig{NoClientAuth: true}
			serverConfig.AddHostKey(ed25519HostKey())
			serverConfig.AddHostKey(rsaSigner)

			listener, err := net.Listen("tcp", "127.0.0.1:0")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				Expect(listener.Close()).To(Or(Succeed(), MatchError(ContainSubstring("use of closed network connection"))))
			})

			go acceptOne(listener, serverConfig)

			conn, err := sshutils.Dial(ctx, listener.Addr().String(), sshutils.WithHostKey(rsaAuthKey))
			Expect(err).NotTo(HaveOccurred())
			Expect(conn.Close()).To(Succeed())
		})

		It("should fail to connect to a server presenting a different key", func(ctx SpecContext) {
			serverConfig := &ssh.ServerConfig{NoClientAuth: true}
			rsaSigner, _ := hostKeySigner()
			serverConfig.AddHostKey(rsaSigner)

			listener, err := net.Listen("tcp", "127.0.0.1:0")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() {
				Expect(listener.Close()).To(Or(Succeed(), MatchError(ContainSubstring("use of closed network connection"))))
			})

			go acceptOne(listener, serverConfig)

			_, otherAuthKey := hostKeySigner()
			_, err = sshutils.Dial(ctx, listener.Addr().String(), sshutils.WithHostKey(otherAuthKey))
			Expect(err).To(MatchError(ContainSubstring("host key mismatch")))
		})
	})

	Describe("#DefaultConfig", func() {
		It("should not set a host key callback", func() {
			Expect(sshutils.DefaultConfig().HostKeyCallback).To(BeNil())
		})
	})

	Describe("#WithKnownHostFallback", func() {
		It("should accept the first host key and reject a changed one", func() {
			config := sshutils.DefaultConfig()
			Expect(sshutils.WithKnownHostFallback()(config)).To(Succeed())

			privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			Expect(err).NotTo(HaveOccurred())
			publicKey, err := ssh.NewPublicKey(&privateKey.PublicKey)
			Expect(err).NotTo(HaveOccurred())

			otherPrivateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			Expect(err).NotTo(HaveOccurred())
			otherPublicKey, err := ssh.NewPublicKey(&otherPrivateKey.PublicKey)
			Expect(err).NotTo(HaveOccurred())

			Expect(config.HostKeyCallback("host:22", &net.IPAddr{}, publicKey)).To(Succeed())
			Expect(config.HostKeyCallback("host:22", &net.IPAddr{}, publicKey)).To(Succeed())
			Expect(config.HostKeyCallback("host:22", &net.IPAddr{}, otherPublicKey)).To(MatchError(ContainSubstring("known host key does not match")))
		})
	})
})

func hostKeySigner() (ssh.Signer, []byte) {
	GinkgoHelper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).NotTo(HaveOccurred())
	signer, err := ssh.NewSignerFromKey(privateKey)
	Expect(err).NotTo(HaveOccurred())
	return signer, ssh.MarshalAuthorizedKey(signer.PublicKey())
}

func ed25519HostKey() ssh.Signer {
	GinkgoHelper()

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	signer, err := ssh.NewSignerFromKey(privateKey)
	Expect(err).NotTo(HaveOccurred())
	return signer
}

func acceptOne(listener net.Listener, serverConfig *ssh.ServerConfig) {
	defer GinkgoRecover()

	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()

	serverConn, chans, reqs, err := ssh.NewServerConn(conn, serverConfig)
	if err != nil {
		return
	}
	defer func() { _ = serverConn.Close() }()

	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		_ = newChannel.Reject(ssh.Prohibited, "")
	}
}
