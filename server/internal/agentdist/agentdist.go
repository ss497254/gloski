// Package agentdist holds what the master hands to devices: agent builds for
// each architecture and the install and uninstall scripts.
package agentdist

import (
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"sync"
)

//go:embed install-agent.sh
var installScript string

//go:embed uninstall-agent.sh
var uninstallScript string

// DefaultDir is where agents are installed on a device.
const DefaultDir = "/tmp/gloski"

// Arches lists the Linux architectures the master can serve.
var Arches = []string{"amd64", "arm64", "arm"}

// Build is one agent binary.
type Build struct {
	Data   []byte
	SHA256 string
}

// Dist serves agent builds. Embedded builds win; fallbackPath (the agent
// binary next to the master) covers the master's own architecture when the
// master was built without embedded agents, as with "go run".
//
// Builds are stored gzip-compressed in the embedded FS (each is ~14MB raw,
// ~5.5MB compressed — a third of the master binary) and are decompressed on
// demand at install time. Only their SHA-256 hashes are cached: retaining
// every architecture's decompressed binary would pin ~40MB in the master's
// heap forever after the first tower-info call.
type Dist struct {
	builds       fs.FS
	fallbackPath string

	mu     sync.Mutex
	hashes map[string]string // arch -> SHA-256 of the decompressed binary ("" = absent)
}

// New creates a Dist. builds may be nil.
func New(builds fs.FS, fallbackPath string) *Dist {
	return &Dist{builds: builds, fallbackPath: fallbackPath, hashes: make(map[string]string)}
}

type gzipReadCloser struct {
	*gzip.Reader
	file io.Closer
}

func (g *gzipReadCloser) Close() error {
	err := g.Reader.Close()
	if ferr := g.file.Close(); err == nil {
		err = ferr
	}
	return err
}

// openBuild opens the decompressed build stream for arch: the .gz embed
// first, then a raw embed (dev builds placed by hand), then the fallback
// binary beside the master. Returns (nil, nil) when absent.
func (d *Dist) openBuild(arch string) (io.ReadCloser, error) {
	base := "gloski-agent-linux-" + arch
	if d.builds != nil {
		if file, err := d.builds.Open(base + ".gz"); err == nil {
			gz, err := gzip.NewReader(file)
			if err != nil {
				file.Close()
				return nil, err
			}
			return &gzipReadCloser{Reader: gz, file: file}, nil
		}
		if file, err := d.builds.Open(base); err == nil {
			return file, nil
		}
	}
	if arch == runtime.GOARCH && runtime.GOOS == "linux" && d.fallbackPath != "" {
		file, err := os.Open(d.fallbackPath)
		if err != nil {
			return nil, nil
		}
		return file, nil
	}
	return nil, nil
}

// present reports whether a build for arch can be served. It goes through
// Hash (cached after first computation) rather than a bare Stat, so a
// corrupt .gz cannot report available while Build would fail.
func (d *Dist) present(arch string) bool {
	_, ok := d.Hash(arch)
	return ok
}

// Hash returns the SHA-256 of the decompressed agent binary for arch,
// computing and caching it by streaming (nothing is retained). The second
// result is false when the master has no build for arch.
func (d *Dist) Hash(arch string) (string, bool) {
	d.mu.Lock()
	hash, cached := d.hashes[arch]
	d.mu.Unlock()
	if cached {
		return hash, hash != ""
	}
	hash = ""
	reader, err := d.openBuild(arch)
	if err == nil && reader != nil {
		sum := sha256.New()
		if _, err := io.Copy(sum, reader); err == nil {
			hash = hex.EncodeToString(sum.Sum(nil))
		}
		reader.Close()
	}
	d.mu.Lock()
	d.hashes[arch] = hash
	d.mu.Unlock()
	return hash, hash != ""
}

// Build returns the decompressed agent for linux/arch, or nil when the
// master has none. Callers that only need the hash should use Hash: Build
// allocates the full binary on every call (install-time use only).
func (d *Dist) Build(arch string) *Build {
	reader, err := d.openBuild(arch)
	if err != nil || reader == nil {
		return nil
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil || len(data) == 0 {
		return nil
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	d.mu.Lock()
	d.hashes[arch] = hash
	d.mu.Unlock()
	return &Build{Data: data, SHA256: hash}
}

// Available reports whether any agent build can be served.
func (d *Dist) Available() bool {
	for _, arch := range Arches {
		if d.present(arch) {
			return true
		}
	}
	return false
}

// InstallParams fills the install script.
type InstallParams struct {
	Dir       string
	MasterURL string // gRPC address the agent connects to
	JoinToken string
	Name      string
	DeployID  string
	// ConfigJSON, when set, is written verbatim instead of generating one from
	// the fields above. The master uses it to keep operator-supplied settings
	// across a reinstall.
	ConfigJSON string
	// Force restarts the agent even when nothing changed.
	Force bool
}

// InstallScript renders the installer for one device.
func (d *Dist) InstallScript(p InstallParams) string {
	if p.Dir == "" {
		p.Dir = DefaultDir
	}
	sha := func(arch string) string {
		hash, _ := d.Hash(arch)
		return hash
	}
	config := []byte(p.ConfigJSON)
	if len(config) == 0 {
		config, _ = json.MarshalIndent(map[string]any{
			"agent": map[string]any{
				"master_url": p.MasterURL,
				"join_token": p.JoinToken,
				"name":       oneLine(p.Name),
				"deploy_id":  p.DeployID,
			},
		}, "", "  ")
	}
	force := "0"
	if p.Force {
		force = "1"
	}
	return strings.NewReplacer(
		"@@DIR@@", Quote(p.Dir),
		"@@FORCE@@", force,
		"@@CONFIG@@", string(config),
		"@@SHA_AMD64@@", Quote(sha("amd64")),
		"@@SHA_ARM64@@", Quote(sha("arm64")),
		"@@SHA_ARM@@", Quote(sha("arm")),
	).Replace(installScript)
}

// UninstallScript renders the uninstaller. With stopOnly it stops the agent
// but leaves the files.
func UninstallScript(dir string, stopOnly bool) string {
	if dir == "" {
		dir = DefaultDir
	}
	mode := "remove"
	if stopOnly {
		mode = "stop"
	}
	return strings.NewReplacer("@@DIR@@", Quote(dir), "@@MODE@@", mode).Replace(uninstallScript)
}

func oneLine(value string) string {
	return strings.TrimSpace(strings.NewReplacer("\n", " ", "\r", " ").Replace(value))
}

// Quote shell-quotes a value for safe interpolation into a remote shell
// command: single quotes, with embedded quotes escaped the POSIX way. This
// is the one quoting helper for install scripts and provisioning commands.
func Quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// FileSHA256 returns the hex SHA-256 of a file's contents, or "" when the
// file cannot be read. Callers compare it with the build the master would
// install to decide whether an agent must be replaced.
func FileSHA256(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// Builds lists the architectures that can be served.
func (d *Dist) Builds() []string {
	available := []string{}
	for _, arch := range Arches {
		if d.present(arch) {
			available = append(available, arch)
		}
	}
	return available
}
