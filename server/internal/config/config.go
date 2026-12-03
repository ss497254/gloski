// Package config defines Gloski's configuration, defaults and environment
// overrides. The same types hold master and agent settings; each binary reads
// the fields for its side.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Operating modes accepted in Config.Mode. The gloski binary only runs
// ModeMaster; gloski-agent forces ModeAgent.
const (
	ModeMaster = "master"
	ModeAgent  = "agent"
)

// DefaultDataDir is where the master keeps its database, logs and agent
// builds. It is relative on purpose: a binary run from a directory keeps its
// state in <working directory>/data, so "just run it" needs no setup.
const DefaultDataDir = "data"

// ProbeDefinition is one native probe supplied by the master. Kind is tcp,
// http, dns or tls; interval and timeout are duration strings such as "5m".
type ProbeDefinition struct {
	Kind       string `json:"kind"`
	Target     string `json:"target"`
	Accepted   []int  `json:"accepted,omitempty"`
	Interval   string `json:"interval,omitempty"`
	Timeout    string `json:"timeout,omitempty"`
	SkipVerify bool   `json:"skip_verify,omitempty"`
}

// Config is the complete configuration for a master or agent process. Values
// come from defaults, an optional JSON file, then environment variables.
type Config struct {
	// Operating mode: master (default) or agent.
	Mode string `json:"mode"`

	// Server settings
	Host            string `json:"host"`
	Port            int    `json:"port"`
	ShutdownTimeout int    `json:"shutdown_timeout"` // Shutdown timeout in seconds (default: 5)

	// Data directory
	DataDir string `json:"data_dir"` // Directory for database and logs (default: ./data)

	// Authentication
	APIKey string `json:"api_key"` // API key for authentication

	// JWT Authentication (asymmetric - public key only for verification)
	JWTPublicKey     string `json:"jwt_public_key"`      // PEM-encoded RSA public key
	JWTPublicKeyFile string `json:"jwt_public_key_file"` // Path to PEM file (alternative to inline key)

	// Security
	// AllowedOrigins lists extra browser origins that may call the API. Empty
	// means same-origin only; "*" disables the check.
	AllowedOrigins []string `json:"allowed_origins"`
	AllowedPaths   []string `json:"allowed_paths"` // empty = allow all

	// Probes are optional native checks run on devices. Empty means no native
	// checks are scheduled. Set with GLOSKI_PROBES as a JSON array.
	Probes []ProbeDefinition `json:"probes"`

	// Shell settings
	Shell string `json:"shell"`

	// Logging
	LogLevel string `json:"log_level"` // debug, info, warn, error
	// ObservabilityLevel is full (default), normal or lean. It controls log
	// volume, spans, header capture and metrics verbosity with one switch.
	ObservabilityLevel string `json:"observability_level"`

	// Master settings
	Master MasterConfig `json:"master"`

	// Device agent settings
	Agent AgentConfig `json:"agent"`

	// Tailscale LocalAPI settings
	Tailscale TailscaleConfig `json:"tailscale"`

	// sourceFile is the config file Load read, if any. It is not serialized.
	sourceFile string
	// pins maps web settings fixed by the file or environment to their source.
	pins map[string]string
}

// TailscaleConfig controls access to the local tailscaled API.
type TailscaleConfig struct {
	// Socket is the tailscaled Unix socket path. Auto-discovered when empty.
	Socket string `json:"socket"`
}

// MasterConfig holds settings for the control tower.
type MasterConfig struct {
	// WebDir optionally serves the dashboard from a directory instead of the
	// copy embedded in the binary (useful while developing the frontend).
	WebDir string `json:"web_dir"`
	// JoinToken is the one-time token agents use to enroll. If empty, one is generated.
	JoinToken string `json:"join_token"`
	// DeviceTimeout is how long without a heartbeat before a device is shown offline (seconds).
	DeviceTimeout int `json:"device_timeout"`
	// HeartbeatInterval is the interval advertised to agents (seconds).
	HeartbeatInterval int `json:"heartbeat_interval"`
	// AgentBinary is the path to gloski-agent used for SSH deployments.
	// If empty, the master looks next to its own binary.
	AgentBinary string `json:"agent_binary"`
	// SSHKeyFile is an optional private key passed to ssh for deployments.
	SSHKeyFile string `json:"ssh_key_file"`
	// DeployTimeout is the maximum time for an SSH deployment (seconds).
	DeployTimeout int `json:"deploy_timeout"`
	// AgentGrace is how long an agent may go without reaching the master before
	// it stops everything it started and exits (seconds). The master reinstalls
	// it when it can. The Settings page can change it.
	AgentGrace int `json:"agent_grace"`
	// LocalAgent controls whether the master also runs an agent for itself.
	LocalAgent bool `json:"local_agent"`
	// LocalAgentName overrides the display name of the master device.
	LocalAgentName string `json:"local_agent_name"`
	// AgentGRPCPort is the remote agent port. The master binds it on every
	// local address and advertises it with the Tailscale address when
	// tailscale0 is present.
	AgentGRPCPort int `json:"agent_grpc_port"`
	// AgentGRPCURL overrides the address given to deployed agents.
	AgentGRPCURL string `json:"agent_grpc_url"`
}

// AgentConfig holds settings for a device agent.
type AgentConfig struct {
	// MasterURL is the base URL of the control tower (e.g. https://gloski.tailnet.ts.net).
	MasterURL string `json:"master_url"`
	// JoinToken is the enrollment token issued by the master.
	JoinToken string `json:"join_token"`
	// Name is the display name for this device (default: hostname).
	Name string `json:"name"`
	// HeartbeatInterval is how often to report to the master (seconds).
	HeartbeatInterval int `json:"heartbeat_interval"`
	// DeployID links this agent to the master deployment that started it.
	DeployID string `json:"deploy_id"`
	// Master marks the agent running on the control tower itself.
	Master bool `json:"master"`
}

// DefaultConfig returns the built-in defaults before the config file and
// environment are applied.
func DefaultConfig() *Config {
	return &Config{
		Mode:               ModeMaster,
		Host:               "127.0.0.1",
		Port:               8080,
		ShutdownTimeout:    5,
		DataDir:            DefaultDataDir,
		AllowedOrigins:     []string{},
		AllowedPaths:       []string{},
		Shell:              getDefaultShell(),
		LogLevel:           "info",
		ObservabilityLevel: "full",
		Master: MasterConfig{
			WebDir:            "",
			DeviceTimeout:     45,
			HeartbeatInterval: 10,
			DeployTimeout:     120,
			AgentGrace:        300,
			LocalAgent:        true,
			AgentGRPCPort:     9090,
		},
		Agent: AgentConfig{
			HeartbeatInterval: 10,
		},
		Tailscale: TailscaleConfig{},
	}
}

// MasterDBPath returns the path to the master's SQLite database.
func (c *Config) MasterDBPath() string {
	return filepath.Join(c.DataDir, "master.db")
}

// Load reads the optional JSON config file, applies environment overrides and
// validates the result. With no explicit path it uses <data_dir>/config.json
// when that file exists; GLOSKI_DATA_DIR chooses which data directory is
// checked. Everything stays optional: no file means built-in defaults.
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	if path == "" {
		path = discoverConfigPath(cfg)
	}

	// An explicitly requested config file must exist and must not carry keys
	// we do not understand; silently using defaults hides operator mistakes.
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read config file %q: %w", path, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(cfg); err != nil {
			return nil, fmt.Errorf("failed to parse config file %q: %w", path, err)
		}
		if abs, err := filepath.Abs(path); err == nil {
			cfg.sourceFile = abs
		} else {
			cfg.sourceFile = path
		}
		cfg.pins = filePins(cfg, data, cfg.sourceFile)
	}

	// Override with environment variables
	cfg.loadFromEnv()
	cfg.pins = envPins(cfg.pins)

	// Validate configuration
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// discoverConfigPath looks for the conventional config file in the data
// directory, which is where "gloski setup" writes it.
func discoverConfigPath(cfg *Config) string {
	dir := cfg.DataDir
	if env := strings.TrimSpace(os.Getenv("GLOSKI_DATA_DIR")); env != "" {
		dir = env
	}
	candidate := filepath.Join(dir, "config.json")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

// SourceFile returns the config file Load read, or "" when it used defaults.
func (c *Config) SourceFile() string {
	return c.sourceFile
}

// Validate re-checks the configuration after callers apply flag overrides.
func (c *Config) Validate() error {
	return c.validate()
}

func (c *Config) validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = DefaultDataDir
	}
	// Resolve once so the database, logs and lock all point at the same place
	// no matter which directory a later process is started from.
	if abs, err := filepath.Abs(c.DataDir); err == nil {
		c.DataDir = abs
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid port: %d", c.Port)
	}

	switch c.Mode {
	case ModeMaster:
		// Master user auth is optional. Agent endpoints use per-device tokens.
		if c.Master.DeviceTimeout <= 0 {
			c.Master.DeviceTimeout = 45
		}
		if c.Master.HeartbeatInterval <= 0 {
			c.Master.HeartbeatInterval = 10
		}
		if c.Master.DeployTimeout <= 0 {
			c.Master.DeployTimeout = 120
		}
		if c.Master.AgentGrace <= 0 {
			c.Master.AgentGrace = 300
		}
	case ModeAgent:
		// The device token is assigned during enrollment, so API auth is not
		// required in the local config.
		if c.Agent.HeartbeatInterval <= 0 {
			c.Agent.HeartbeatInterval = 10
		}
	default:
		return fmt.Errorf("invalid mode %q (expected master or agent)", c.Mode)
	}

	// Load JWT public key from file if specified
	if c.JWTPublicKeyFile != "" && c.JWTPublicKey == "" {
		data, err := os.ReadFile(c.JWTPublicKeyFile)
		if err != nil {
			return fmt.Errorf("failed to read JWT public key file: %w", err)
		}
		c.JWTPublicKey = string(data)
	}

	return nil
}

// Addr returns the host:port the dashboard listens on.
func (c *Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// startupFile is what Save writes: only what the master needs before the
// dashboard is up. Everything else is set from the Settings page; a value
// written here would pin it there.
type startupFile struct {
	DataDir          string        `json:"data_dir"`
	Host             string        `json:"host"`
	Port             int           `json:"port"`
	APIKey           string        `json:"api_key,omitempty"`
	JWTPublicKeyFile string        `json:"jwt_public_key_file,omitempty"`
	Master           startupMaster `json:"master"`
}

type startupMaster struct {
	WebDir        string `json:"web_dir,omitempty"`
	LocalAgent    bool   `json:"local_agent"`
	AgentGRPCPort int    `json:"agent_grpc_port"`
}

// Save writes the startup fields as JSON with owner-only permissions. When the
// file exists, its other fields (allowed_paths, join_token, a pinned setting)
// are kept as they are: Save only replaces the startup fields.
func (c *Config) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	startup, err := json.Marshal(startupFile{
		DataDir:          c.DataDir,
		Host:             c.Host,
		Port:             c.Port,
		APIKey:           c.APIKey,
		JWTPublicKeyFile: c.JWTPublicKeyFile,
		Master: startupMaster{
			WebDir:        c.Master.WebDir,
			LocalAgent:    c.Master.LocalAgent,
			AgentGRPCPort: c.Master.AgentGRPCPort,
		},
	})
	if err != nil {
		return err
	}
	var fields map[string]any
	if err := json.Unmarshal(startup, &fields); err != nil {
		return err
	}

	merged := map[string]any{}
	if existing, err := os.ReadFile(path); err == nil {
		// An unreadable old file is replaced rather than blocking the save.
		_ = json.Unmarshal(existing, &merged)
		if merged == nil {
			merged = map[string]any{}
		}
	}
	for key, value := range fields {
		if key != "master" {
			merged[key] = value
			continue
		}
		master, _ := merged["master"].(map[string]any)
		if master == nil {
			master = map[string]any{}
		}
		for mk, mv := range value.(map[string]any) {
			master[mk] = mv
		}
		merged["master"] = master
	}

	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// IsPathAllowed reports whether path is inside one of AllowedPaths. An empty
// list allows every path.
func (c *Config) IsPathAllowed(path string) bool {
	if len(c.AllowedPaths) == 0 {
		return true
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}

	for _, allowed := range c.AllowedPaths {
		allowedAbs, err := filepath.Abs(allowed)
		if err != nil {
			continue
		}
		// Check if path is under allowed path or is the allowed path itself
		if absPath == allowedAbs {
			return true
		}
		// Check if absPath is a subdirectory of allowedAbs
		rel, err := filepath.Rel(allowedAbs, absPath)
		if err != nil {
			continue
		}
		// If relative path starts with "..", it's outside the allowed path
		if strings.HasPrefix(rel, "..") {
			continue
		}
		return true
	}

	return false
}

func getDefaultShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/bash"
}
