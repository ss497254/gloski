package config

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
