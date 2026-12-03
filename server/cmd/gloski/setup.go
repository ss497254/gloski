package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ss497254/gloski/internal/config"
)

// setupOptions is everything "gloski setup" writes to the config file. Keeping
// it to the values needed before the dashboard can start means a person can
// finish the rest from the web UI.
type setupOptions struct {
	DataDir   string
	Host      string
	Port      int
	AgentPort int
	Force     bool
	Yes       bool
}

func runSetup(args []string) error {
	opts := setupOptions{
		DataDir:   config.DefaultDataDir,
		Host:      "127.0.0.1",
		Port:      8080,
		AgentPort: 9090,
	}

	flags := flag.NewFlagSet("setup", flag.ExitOnError)
	flags.StringVar(&opts.DataDir, "data", opts.DataDir, "Data directory")
	flags.StringVar(&opts.Host, "host", opts.Host, "Dashboard listen host")
	flags.IntVar(&opts.Port, "port", opts.Port, "Dashboard listen port")
	flags.IntVar(&opts.AgentPort, "agent-port", opts.AgentPort, "Remote agent gRPC port")
	flags.BoolVar(&opts.Force, "force", false, "Overwrite an existing config file")
	flags.BoolVar(&opts.Yes, "yes", false, "Use the defaults without asking")
	_ = flags.Parse(args)

	in := bufio.NewReader(os.Stdin)
	out := os.Stdout
	interactive := !opts.Yes && stdinIsTerminal()

	if interactive {
		fmt.Fprintln(out, "Gloski setup")
		fmt.Fprintln(out, "Press Enter to accept the value in brackets.")
		fmt.Fprintln(out)
		opts.DataDir = promptString(in, out, "Data directory", opts.DataDir)
		opts.Host = promptString(in, out, "Dashboard address (127.0.0.1 = this machine only; 0.0.0.0 = all interfaces)", opts.Host)
		opts.Port = promptInt(in, out, "Dashboard port", opts.Port)
		opts.AgentPort = promptInt(in, out, "Remote agent port", opts.AgentPort)
	}

	if opts.AgentPort < 1 || opts.AgentPort > 65535 {
		return fmt.Errorf("invalid agent port: %d", opts.AgentPort)
	}

	absDataDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return fmt.Errorf("invalid data directory %q: %w", opts.DataDir, err)
	}

	cfg := config.DefaultConfig()
	cfg.DataDir = absDataDir
	cfg.Host = opts.Host
	cfg.Port = opts.Port
	cfg.Master.AgentGRPCPort = opts.AgentPort
	if err := cfg.Validate(); err != nil {
		return err
	}

	configPath := filepath.Join(cfg.DataDir, "config.json")
	if _, err := os.Stat(configPath); err == nil {
		if !opts.Force {
			if !interactive {
				return fmt.Errorf("%s already exists; use -force to overwrite it", configPath)
			}
			if !promptYesNo(in, out, fmt.Sprintf("%s exists. Overwrite it", configPath), false) {
				fmt.Fprintln(out, "Nothing changed.")
				return nil
			}
		}
	}

	if err := cfg.Save(configPath); err != nil {
		return err
	}

	binary, _ := os.Executable()
	if binary == "" {
		binary = "gloski"
	}
	displayHost := cfg.Host
	if displayHost == "0.0.0.0" || displayHost == "::" {
		displayHost = "localhost"
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "Gloski is configured.")
	fmt.Fprintln(out)
	fmt.Fprintf(out, "  config: %s\n", configPath)
	fmt.Fprintf(out, "  data:   %s\n", cfg.DataDir)
	fmt.Fprintf(out, "  http:   http://%s:%d\n", displayHost, cfg.Port)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Run it:")
	fmt.Fprintf(out, "  %s\n", binary)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Or install a user service that starts it at login:")
	fmt.Fprintf(out, "  %s service install -now\n", binary)
	return nil
}

func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func promptString(in *bufio.Reader, out *os.File, label, def string) string {
	fmt.Fprintf(out, "%s [%s]: ", label, def)
	line, _ := in.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func promptInt(in *bufio.Reader, out *os.File, label string, def int) int {
	for {
		raw := strings.TrimSpace(promptString(in, out, label, strconv.Itoa(def)))
		if raw == "" {
			return def
		}
		value, err := strconv.Atoi(raw)
		if err == nil {
			return value
		}
		fmt.Fprintf(out, "  enter a number, for example %d\n", def)
	}
}

func promptYesNo(in *bufio.Reader, out *os.File, label string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	fmt.Fprintf(out, "%s %s: ", label, hint)
	line, _ := in.ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "" {
		return def
	}
	return line == "y" || line == "yes"
}
