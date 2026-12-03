package provisioning

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// agentSignerTimeout bounds the master's conversation with ssh-agent while it
// lists identities. Keys on disk are always tried as a fallback.
const agentSignerTimeout = 2 * time.Second

// AuthNone is the auth method reported when the device let the master in
// without a key: SSH tries "none" first and Tailscale SSH accepts it.
const AuthNone = "none (Tailscale SSH)"

func (i *Installer) connect(ctx context.Context, target Target) (*ssh.Client, error) {
	client, _, err := i.connectAuth(ctx, target)
	return client, err
}

// connectAuth opens an SSH connection and also reports which auth method the
// device accepted: AuthNone, "ssh-agent key" or "key <path>".
func (i *Installer) connectAuth(ctx context.Context, target Target) (*ssh.Client, string, error) {
	// The ssh client asks a method for its keys only when it tries that
	// method, and tries them in order after "none" fails. The last one asked
	// is therefore the one that worked; none asked means "none" worked.
	used := ""
	auth, cleanup, err := i.authMethods(func(label string) { used = label })
	if err != nil {
		return nil, "", err
	}
	defer cleanup()

	hostKey, err := i.hostKeyCallback()
	if err != nil {
		return nil, "", err
	}

	user := target.User
	if user == "" {
		user = currentUser()
	}
	if user == "" {
		return nil, "", errors.New("ssh user is required")
	}

	config := &ssh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: hostKey,
		Timeout:         10 * time.Second,
	}
	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.SSHPort))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", errcode.Wrap(errcode.SSHUnreachable, fmt.Errorf("cannot reach %s over SSH (is the device on and on the tailnet?): %w", addr, err))
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	clientConn, channels, requests, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		var keyErr *knownhosts.KeyError
		switch {
		case errors.As(err, &keyErr):
			return nil, "", errcode.Wrap(errcode.SSHHostKeyChanged, fmt.Errorf("%w: %s presented a different key than last time (it was probably reinstalled)", ErrHostKeyChanged, addr))
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, "", errcode.Wrap(errcode.SSHAuthFailed, fmt.Errorf("%s refused SSH login for user %q; enable Tailscale SSH on the device or add the master's public key to that user's authorized_keys", addr, user))
		default:
			return nil, "", fmt.Errorf("ssh handshake with %s: %w", addr, err)
		}
	}
	if used == "" {
		used = AuthNone
	}
	return ssh.NewClient(clientConn, channels, requests), used, nil
}

// authMethods lists the key methods to offer. onTry, when set, is called with
// a label each time the ssh client tries one of them.
func (i *Installer) authMethods(onTry func(label string)) ([]ssh.AuthMethod, func(), error) {
	offer := func(label string, signers ...ssh.Signer) ssh.AuthMethod {
		return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			if onTry != nil {
				onTry(label)
			}
			return signers, nil
		})
	}
	var methods []ssh.AuthMethod
	var closers []io.Closer
	cleanup := func() {
		for _, closer := range closers {
			_ = closer.Close()
		}
	}

	if socket := os.Getenv("SSH_AUTH_SOCK"); socket != "" {
		conn, err := (&net.Dialer{Timeout: agentSignerTimeout}).Dial("unix", socket)
		if err == nil {
			// An agent with no identities must not be added as an auth
			// method: the ssh client then gives up before trying keys from
			// disk. Ask it for its signers first, with a deadline so a dead
			// agent (or a hardware token waiting for a touch) cannot stall
			// a deploy or a diagnosis. Clear it before the handshake signs.
			_ = conn.SetDeadline(time.Now().Add(agentSignerTimeout))
			signers, signerErr := agent.NewClient(conn).Signers()
			_ = conn.SetDeadline(time.Time{})
			if signerErr == nil && len(signers) > 0 {
				methods = append(methods, offer("ssh-agent key", signers...))
				closers = append(closers, conn)
			} else {
				_ = conn.Close()
			}
		}
	}

	configured := i.KeyFile()
	for _, keyPath := range keyFiles(configured) {
		signer, err := loadSigner(keyPath, i.KeyPassphrase)
		if err != nil {
			if keyPath == configured {
				cleanup()
				return nil, func() {}, errcode.Wrap(errcode.SSHKeyUnreadable, fmt.Errorf("failed to load ssh key %s: %w", keyPath, err))
			}
			continue
		}
		methods = append(methods, offer("key "+keyPath, signer))
	}

	// No keys is not an error. The SSH protocol tries "none" auth first, and
	// Tailscale SSH accepts it on tailnet peers that offer Tailscale SSH. That
	// is the key-less rescue path when an agent is down and this master has no
	// key to offer; a device that only accepts keys reports an auth failure
	// below instead.
	return methods, cleanup, nil
}

func keyFiles(configured string) []string {
	if configured != "" {
		return []string{configured}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(home, ".ssh", "id_ecdsa"),
		filepath.Join(home, ".ssh", "id_rsa"),
	}
}

func loadSigner(path, passphrase string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
	}
	return ssh.ParsePrivateKey(data)
}

func (i *Installer) hostKeyCallback() (ssh.HostKeyCallback, error) {
	knownHosts := i.KnownHosts
	if knownHosts == "" {
		knownHosts = filepath.Join(os.TempDir(), "gloski-known_hosts")
	}
	if err := os.MkdirAll(filepath.Dir(knownHosts), 0700); err != nil {
		return nil, fmt.Errorf("failed to create known_hosts directory: %w", err)
	}
	file, err := os.OpenFile(knownHosts, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("failed to create known_hosts file: %w", err)
	}
	_ = file.Close()

	base, err := knownhosts.New(knownHosts)
	if err != nil {
		return nil, fmt.Errorf("failed to read known_hosts: %w", err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := base(hostname, remote, key)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		// Want is empty only for an unknown host. Trust it once; a real
		// mismatch has entries in Want and must be rejected.
		if errors.As(err, &keyErr) && len(keyErr.Want) == 0 {
			return i.trustHost(knownHosts, hostname, key)
		}
		return err
	}, nil
}

func (i *Installer) trustHost(file, hostname string, key ssh.PublicKey) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	normalized := knownhosts.Normalize(hostname)
	line := knownhosts.Line([]string{normalized}, key)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		return err
	}
	return nil
}

// ErrHostKeyChanged means a device's SSH host key no longer matches the one
// remembered from the first connection.
var ErrHostKeyChanged = errors.New("SSH host key changed")

// ForgetHost drops the remembered host key for a device, so the next
// connection trusts whatever key it presents.
func (i *Installer) ForgetHost(host string, port int) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if port == 0 {
		port = 22
	}
	data, err := os.ReadFile(i.KnownHosts)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	prefix := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port))) + " "
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && !strings.HasPrefix(line, prefix) {
			kept = append(kept, line)
		}
	}
	content := strings.Join(kept, "\n")
	if content != "" {
		content += "\n"
	}
	return os.WriteFile(i.KnownHosts, []byte(content), 0600)
}
