package apikeys

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"golang.org/x/crypto/ssh"
)

// GeneratedTypes is PrivateKey::GENERATABLE_TYPES.
var GeneratedTypes = []string{"ed25519", "rsa", mldsa[len("ssh-"):]}

const generatedComment = "coolify-generated-ssh-key"

// Generate is the private key of generateSSHKey().
func Generate(ctx context.Context, kind string) (string, error) {
	switch kind {
	case "ed25519":
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		block, err := ssh.MarshalPrivateKey(private, "phpseclib-generated-key")
		if err != nil {
			return "", err
		}
		return text(block), nil
	case "rsa":
		private, err := rsa.GenerateKey(rand.Reader, 4096)
		if err != nil {
			return "", err
		}
		return text(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(private)}), nil
	}
	if !slices.Contains(GeneratedTypes, kind) {
		return "", errors.New("Invalid key type")
	}
	// Go has no composite ML-DSA keys yet.
	directory, err := os.MkdirTemp("", "ssh-key-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "key")
	var problem bytes.Buffer
	command := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", kind, "-N", "", "-C", generatedComment, "-f", path)
	command.Stderr = &problem
	if err := command.Run(); err != nil {
		return "", errors.New("ssh-keygen failed: " + problem.String())
	}
	private, err := os.ReadFile(path)
	return string(private), err
}

func text(block *pem.Block) string { return string(bytes.TrimSpace(pem.EncodeToMemory(block))) }
