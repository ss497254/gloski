// Package config defines Gloski's configuration, defaults and environment
// overrides. The same types hold master and agent settings; each binary reads
// the fields for its side.
package config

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
