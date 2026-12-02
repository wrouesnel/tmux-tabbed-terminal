package tmux_tabbed_terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"time"

	"github.com/wrouesnel/ctxstdio"
	"github.com/wrouesnel/kongutil"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/askpass"
	"github.com/wrouesnel/tmux-tabbed-terminal/pkg/attention"
	"github.com/wrouesnel/tmux-tabbed-terminal/version"

	"github.com/chigopher/pathlib"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/alecthomas/kong"
)

// Name is the name of this subapplication.
const Name = "tmux-tabbed-terminal"

// CLIConfig is the root command line configuration parsed by kong.
type CLIConfig struct {
	Version kong.VersionFlag `help:"Show version number"`

	CpuProfile bool `help:"Enable CPU Profiling"`
	MemProfile bool `help:"Enable Memory Profiling"`
	// MemProfileEvery writes a memory profile at each interval, for comparing two of
	// them: Windows has no signal to ask for one.
	MemProfileEvery time.Duration `help:"Write a memory profile at this interval, as well as on SIGUSR1 (0 for never)"`
	// CpuProfileDelay and CpuProfileFor profile a stretch of a run, written when it ends,
	// rather than the whole run, written at exit, which on Windows may not come cleanly.
	CpuProfileDelay time.Duration `help:"With --cpu-profile, start profiling after this long"`
	CpuProfileFor   time.Duration `help:"With --cpu-profile, stop profiling, and write the profile, after this long (0 for at exit)"`

	CpuProfileOutputPath string `default:"${application_name}.cpu.pprof"      help:"CPU Profiling Output Path"`
	MemProfileOutputPath string `default:"${application_name}.mem.pprof"      help:"Memory Profiling Output Path"`
	GoRoutineOutputPath  string `default:"${application_name}.goroutines.txt" help:"Go Routine Dump Output Path"`

	Logging struct {
		Level       string   `default:"info"    help:"logging level"`
		Format      string   `default:"console" enum:"console,json"    help:"logging format (${enum})"`
		OutputPaths []string `default:"stderr"  help:"Paths to log to"`
	} `embed:"" prefix:"log-"`

	ConfigFile *pathlib.Path `help:"Path to the configuration file (default: ${default_configpath})"`

	Run    RunCmd    `cmd:"" default:"withargs"                       help:"Open a terminal window (default)"`
	Config ConfigCmd `cmd:"" help:"Print the configuration in effect"`
}

// defaultConfigPath returns the configuration file in the user's XDG config directory.
func defaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, version.Name, "config.yml")
}

// kongExit carries an exit code requested by kong (e.g. for --help or --version) out of the
// parser so Entrypoint can return it instead of the process exiting.
type kongExit struct {
	code int
}

// nextFreePath returns the first of base.0, base.1, ... which does not exist yet, so repeated
// profile dumps don't overwrite each other.
func nextFreePath(base string) (string, bool) {
	for idx := 0; idx <= 1000000; idx++ {
		outputPath := fmt.Sprintf("%v.%v", base, idx)
		if _, err := os.Stat(outputPath); errors.Is(err, os.ErrNotExist) {
			return outputPath, true
		}
	}
	return "", false
}

// Entrypoint is the real application entrypoint. This structure allows test packages to E2E-style tests invoking commmands
// as though they are on the command line, but using built-in coverage tools. Stub-main under the `cmd` package calls this
// function with os.Args[1:].
func Entrypoint(ctx context.Context, args []string) (exitCode int) {
	stdOut := ctxstdio.StdOut(ctx)
	stdErr := ctxstdio.StdErr(ctx)

	// ssh runs this program as its SSH_ASKPASS, with only its prompt as an argument, to
	// ask the running application for a passphrase. Its output is the answer, so nothing
	// else may be written to it.
	if os.Getenv(askpass.ModeEnv) == "1" {
		return askpass.Main(ctx, args, stdOut, stdErr)
	}
	// A program in tmux, such as a Claude Code hook, asks for attention. It runs apart
	// from the rest, without the configuration or logging, which it doesn't need.
	if len(args) > 0 && args[0] == attention.Command {
		return attention.Main(ctx, Name, args[1:], os.Stdin, stdErr)
	}

	defer func() {
		if r := recover(); r != nil {
			exit, ok := r.(kongExit)
			if !ok {
				panic(r)
			}
			exitCode = exit.code
		}
	}()

	appCtx, appCancel := context.WithCancel(ctx)
	defer appCancel()

	deferredLogs := []string{}

	// Command line parsing can now happen
	vars := kong.Vars{
		"version":            version.Version,
		"default_configpath": defaultConfigPath(),
		"application_name":   fmt.Sprintf("%s-%s", version.Name, Name),
	}

	// cli is the root entrypoint config parsed by kong and made available to subcommands via
	// a binding.
	var cli CLIConfig

	parser, err := kong.New(&cli,
		kong.Name(Name),
		kong.Description(version.Description),
		kong.DefaultEnvars(version.Name),
		kong.Writers(stdOut, stdErr),
		kong.Exit(func(code int) { panic(kongExit{code: code}) }),
		kongutil.PathlibMapper(),
		vars)
	if err != nil {
		_, _ = fmt.Fprintf(stdErr, "Failure while building command line parser: %v\n", err)
		return 1
	}

	kongCtx, err := parser.Parse(args)
	parser.FatalIfErrorf(err)

	// Initialize logging as soon as possible
	logConfig := zap.NewProductionConfig()
	if err := logConfig.Level.UnmarshalText([]byte(cli.Logging.Level)); err != nil {
		deferredLogs = append(deferredLogs, err.Error())
	}
	logConfig.Encoding = cli.Logging.Format
	logConfig.EncoderConfig.EncodeTime = zapcore.RFC3339TimeEncoder
	if cli.Logging.Format == "console" {
		logConfig.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}
	logConfig.OutputPaths = cli.Logging.OutputPaths

	logger, err := logConfig.Build()
	if err != nil {
		// Error unhandled since this is a very early failure
		_, _ = io.WriteString(stdErr, "Failure while building logger\n")
		return 1
	}
	defer func() { _ = logger.Sync() }()

	collectMemoryProfile := func() {
		if cli.MemProfileOutputPath == "" {
			logger.Warn("Memory profile requested but writing output disabled")
			return
		}
		outputPath, ok := nextFreePath(cli.MemProfileOutputPath)
		if !ok {
			logger.Error("Didn't find a usable file to write the dump to!")
			return
		}
		logger.Info("Writing Memory Profile: Started", zap.String("filename", outputPath))
		f, err := os.Create(outputPath)
		if err != nil {
			logger.Error("Could not create memory profile output", zap.String("filename", outputPath))
			return
		}
		defer f.Close()
		runtime.GC()
		if err := pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
			logger.Error("Writing Memory Profile: Error", zap.Error(err))
			return
		}
		logger.Info("Writing Memory Profile: Success", zap.String("filename", outputPath))
	}

	logGoRoutineProfile := func() {
		if cli.GoRoutineOutputPath == "" {
			logger.Warn("Go routine profile requested but writing output disabled")
			return
		}
		outputPath, ok := nextFreePath(cli.GoRoutineOutputPath)
		if !ok {
			logger.Error("Didn't find a usable file to write the dump to!")
			return
		}
		logger.Info("Writing Go Routine Stack Dump: Start", zap.String("filename", outputPath))
		f, err := os.Create(outputPath)
		if err != nil {
			logger.Error("Could not create goroutines output", zap.String("filename", outputPath))
			return
		}
		defer f.Close()

		if err := pprof.Lookup("goroutine").WriteTo(f, 1); err != nil {
			logger.Error("Writing Go Routine Stack Dump: Error", zap.Error(err))
		} else {
			logger.Info("Writing Go Routine Stack Dump: Success", zap.String("filename", outputPath))
		}
	}
	// Install as the global logger
	defer zap.ReplaceGlobals(logger)()

	logger.Debug("Configuring signal handling")
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, handledSignals...)
	// Stop signal delivery on return so repeated calls (e.g. from tests) don't leak handlers.
	defer func() {
		signal.Stop(sigCh)
		close(sigCh)
	}()
	sigCtx, cancelFn := context.WithCancel(appCtx)
	defer cancelFn()
	go func() {
		for sig := range sigCh {
			switch sig {
			case memProfileSignal:
				logger.Info("Caught signal - collecting memory profile", zap.String("signal", sig.String()))
				collectMemoryProfile()
			case goRoutineDumpSignal:
				logger.Info("Caught signal - dumping current goroutines", zap.String("signal", sig.String()))
				logGoRoutineProfile()
			default:
				logger.Info("Caught signal - exiting", zap.String("signal", sig.String()))
				cancelFn()
			}
		}
		logger.Debug("Signal handling channel closed")
	}()

	if cli.MemProfileEvery > 0 {
		go func() {
			ticker := time.NewTicker(cli.MemProfileEvery)
			defer ticker.Stop()
			for {
				select {
				case <-sigCtx.Done():
					return
				case <-ticker.C:
					collectMemoryProfile()
				}
			}
		}()
	}

	// Emit deferred logs
	for _, line := range deferredLogs {
		logger.Error(line)
	}

	// config is the main configuration file. The default one is optional, but a file
	// named on the command line must exist.
	config := DefaultConfig()
	configFile := cli.ConfigFile
	if configFile == nil {
		configFile = pathlib.NewPath(defaultConfigPath())
		if exists, _ := configFile.Exists(); !exists {
			logger.Debug("No configuration file: using defaults", zap.String("filename", configFile.String()))
			configFile = nil
		}
	}
	if configFile != nil {
		if err := UnmarshalConfig(configFile, &config); err != nil {
			logger.Error("Could not load configuration file", zap.String("filename", configFile.String()), zap.Error(err))
			return 1
		}
	}

	// Main application context
	kongCtx.BindTo(sigCtx, (*context.Context)(nil))
	// Main command line
	kongCtx.Bind(&cli)
	// Main config file
	kongCtx.Bind(&config)
	// kongCtx if needed.
	kongCtx.Bind(kongCtx)

	if cli.CpuProfile {
		logger.Info("Writing CPU profile", zap.String("filename", cli.CpuProfileOutputPath))
		f, err := os.Create(cli.CpuProfileOutputPath)
		if err != nil {
			logger.Error("Could not create CPU profile output", zap.String("filename", cli.CpuProfileOutputPath), zap.Error(err))
			return 1
		}
		defer f.Close() // error handling omitted for example
		start := func() error {
			if err := pprof.StartCPUProfile(f); err != nil {
				return err
			}
			if cli.CpuProfileFor > 0 {
				time.AfterFunc(cli.CpuProfileFor, func() {
					pprof.StopCPUProfile()
					logger.Info("CPU profile written", zap.String("filename", cli.CpuProfileOutputPath))
				})
			}
			return nil
		}
		if cli.CpuProfileDelay > 0 {
			time.AfterFunc(cli.CpuProfileDelay, func() {
				if err := start(); err != nil {
					logger.Error("Could not start CPU profile", zap.Error(err))
				}
			})
		} else if err := start(); err != nil {
			logger.Error("Could not start CPU profile", zap.Error(err))
			return 1
		}
		// Stopping twice is harmless, and stopping before starting does nothing.
		defer pprof.StopCPUProfile()
	}

	runErr := kongCtx.Run()
	if runErr != nil {
		logger.Error("Error from command", zap.Error(runErr))
	}

	if cli.MemProfile {
		collectMemoryProfile()
	}

	if runErr != nil {
		logger.Warn("Exiting with error")
		return 1
	}
	logger.Info("Exiting normally")
	return 0
}
