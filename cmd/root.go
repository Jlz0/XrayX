package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/fsnotify/fsnotify"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Jlz0/XrayX/internal/errs"
	"github.com/Jlz0/XrayX/internal/logging"
	"github.com/Jlz0/XrayX/internal/version"
	"github.com/Jlz0/XrayX/panel"
)

const defaultConfigName = "config.yml"

var (
	cfgFile string
	rootCmd = &cobra.Command{
		Use:   version.Codename,
		Short: version.Intro,
		Run: func(cmd *cobra.Command, args []string) {
			if err := run(); err != nil {
				log.Errorf("XrayX exited with a fatal error: %v", err)
				os.Exit(1)
			}
		},
	}
)

func init() {
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", "",
		fmt.Sprintf("Path to the configuration file (default ./%s)", defaultConfigName))
}

// Execute runs the root command.
func Execute() error {
	return rootCmd.Execute()
}

// run is the process lifetime: load and validate the configuration, start the
// runtime, watch the configuration file and block until a termination signal.
//
// It returns an error only for conditions that prevent any service from running
// (unreadable/invalid configuration, unusable core instance). A panel that is
// temporarily unreachable is handled inside the panel runtime and does not abort
// the process.
func run() error {
	configPath, err := resolveConfigPath(cfgFile)
	if err != nil {
		return errs.Fatal(err)
	}

	panelConfig, err := parseConfigFile(configPath)
	if err != nil {
		return errs.Fatal(err)
	}

	if err := logging.Setup(panelConfig.LogConfig.Level, panelConfig.LogConfig.Format, panelConfig.LogConfig.Level == "debug"); err != nil {
		return errs.Fatal(err)
	}

	// The banner goes to stdout unconditionally: it is the first thing an
	// operator (or a bug report) needs, including the linked Xray-core version.
	showVersion()
	log.Infof("configuration: %s", configPath)

	p := panel.New(panelConfig)
	if err := p.Start(); err != nil {
		return err
	}
	defer func() {
		if err := p.Close(); err != nil {
			log.Warnf("shutdown: %v", err)
		}
		log.Info("XrayX stopped")
	}()

	stopWatcher := watchConfig(configPath, p)
	defer stopWatcher()

	waitForShutdown()
	return nil
}

// resolveConfigPath turns the -c flag into an absolute, existing file path and
// points Xray-core's asset lookups at the configuration directory.
//
// filepath (not path) is used on purpose: the previous implementation used the
// slash-only helpers, which resolved "-c C:\x\config.yml" to "." on Windows and
// silently searched the wrong directory.
func resolveConfigPath(flagValue string) (string, error) {
	path := flagValue
	if strings.TrimSpace(path) == "" {
		path = defaultConfigName
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve config path %q: %w", path, err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("config file %q is not readable: %w", absolute, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("config path %q is a directory, expected a file", absolute)
	}

	configDir := filepath.Dir(absolute)
	// Do not override explicit operator settings; only provide Xray-core's
	// default asset locations when they were not set from the environment.
	setEnvIfEmpty("XRAY_LOCATION_ASSET", configDir)
	setEnvIfEmpty("XRAY_LOCATION_CONFIG", configDir)
	return absolute, nil
}

func setEnvIfEmpty(key, value string) {
	if os.Getenv(key) == "" {
		if err := os.Setenv(key, value); err != nil {
			log.Warnf("set %s=%s: %v", key, value, err)
		}
	}
}

// isKnownConfigExt reports whether viper can infer a parser from the extension.
func isKnownConfigExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".yml", ".yaml", ".json", ".toml", ".hcl", ".ini", ".properties", ".props", ".prop", ".env":
		return true
	default:
		return false
	}
}

// parseConfigFile reads and validates a configuration file into a fresh Config.
//
// Every call allocates a new Config: this is what keeps a reload from inheriting
// fields that were deleted from the file, which the previous implementation did
// because it unmarshalled into the already populated structure.
func parseConfigFile(path string) (*panel.Config, error) {
	config := viper.New()
	config.SetConfigFile(path)
	// viper infers the parser from the file extension and refuses unknown ones.
	// Release downloads ship the sample as "config.yml", but operators also run
	// the shipped "config.yml.example" directly, so anything that is not a
	// format viper knows about is treated as YAML.
	if !isKnownConfigExt(filepath.Ext(path)) {
		config.SetConfigType("yml")
	}
	if err := config.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("read config file %q: %w", path, err)
	}

	panelConfig := &panel.Config{}
	if err := config.Unmarshal(panelConfig); err != nil {
		return nil, fmt.Errorf("parse config file %q: %w", path, err)
	}
	panelConfig.ApplyDefaults()
	if err := panelConfig.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config file %q: %w", path, err)
	}
	return panelConfig, nil
}

// watchConfig applies configuration changes hot.
//
// Design notes:
//   - fsnotify watches the directory instead of viper.WatchConfig, so editors
//     that save by renaming a temporary file (and ConfigMaps that swap a symlink)
//     still produce an event;
//   - events are debounced into a single reload, and reloads are executed one at
//     a time on a dedicated goroutine, so a burst of writes cannot start two
//     overlapping applies;
//   - a rejected reload leaves the running instance untouched.
func watchConfig(configPath string, p *panel.Panel) func() {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Warnf("configuration hot reload disabled: %v", err)
		return func() {}
	}
	if err := watcher.Add(filepath.Dir(configPath)); err != nil {
		log.Warnf("configuration hot reload disabled: %v", err)
		_ = watcher.Close()
		return func() {}
	}

	done := make(chan struct{})
	reloads := make(chan string, 1)

	// Single reload worker: applies never overlap.
	go func() {
		for {
			select {
			case <-done:
				return
			case <-reloads:
				reloadConfig(configPath, p)
			}
		}
	}()

	go func() {
		for {
			select {
			case <-done:
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if !sameFile(event.Name, configPath) {
					continue
				}
				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Chmod) == 0 {
					continue
				}
				log.Infof("configuration file changed, queuing reload")
				select {
				case reloads <- event.Name:
				default: // a reload is already queued; coalesce
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Warnf("configuration watcher: %v", err)
			}
		}
	}()

	return func() {
		close(done)
		_ = watcher.Close()
	}
}

func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	aInfo, err := os.Stat(a)
	if err != nil {
		return false
	}
	bInfo, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(aInfo, bInfo)
}

// reloadConfig parses the file again and applies it; failures keep the running
// configuration.
func reloadConfig(configPath string, p *panel.Panel) {
	defer func() {
		if r := recover(); r != nil {
			log.Errorf("configuration reload panicked, the running configuration is untouched: %v", r)
		}
	}()

	newConfig, err := parseConfigFile(configPath)
	if err != nil {
		log.Errorf("reload rejected, keeping the running configuration: %v", err)
		return
	}
	if err := p.Apply(newConfig); err != nil {
		log.Errorf("reload failed: %v", err)
	}
}

// waitForShutdown blocks until a termination signal is received. A second signal
// exits immediately instead of waiting for a graceful shutdown.
func waitForShutdown() {
	osSignals := make(chan os.Signal, 2)
	signal.Notify(osSignals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(osSignals)

	shutdown := make(chan struct{})
	go func() {
		first, ok := <-osSignals
		if !ok {
			close(shutdown)
			return
		}
		log.Infof("received signal %s, shutting down gracefully (send it again to force exit)", first)
		close(shutdown)
		if second, ok := <-osSignals; ok {
			log.Errorf("received signal %s again, forcing exit", second)
			os.Exit(1)
		}
	}()

	<-shutdown
}
