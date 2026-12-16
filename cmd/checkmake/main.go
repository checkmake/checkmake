package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/checkmake/checkmake/config"
	"github.com/checkmake/checkmake/formatters"
	"github.com/checkmake/checkmake/logger"
	"github.com/checkmake/checkmake/parser"
	"github.com/checkmake/checkmake/rules"
	"github.com/checkmake/checkmake/validator"
	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
	"github.com/spf13/cobra"
)

var (
	version   = ""
	buildTime = ""
	builder   = ""
	goversion = ""

	cfgPath string
	debug   bool
	format  string
	output  string
)

// defaultConfigNames lists the file names checkmake looks for when the
// --config flag is not passed. Each name is tried in the working directory
// first and in the user's home directory second.
var defaultConfigNames = []string{"checkmake.ini", ".checkmake.ini"}

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "checkmake [flags] [makefile...]",
		Short:        "Validate Makefiles for common issues",
		Long:         "checkmake scans Makefiles and reports potential issues according to configurable rules.",
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				_ = cmd.Help()
				return nil
			}
			return runCheckmake(cmd, args)
		},
	}

	cmd.PersistentFlags().BoolVar(&debug, "debug", false, "Enable debug mode")
	cmd.PersistentFlags().StringVar(&cfgPath, "config", "checkmake.ini", "Configuration file to read")
	cmd.PersistentFlags().StringVar(&format, "format", "", "Custom Go template for text output (ignored in JSON mode)")
	cmd.PersistentFlags().StringVarP(&output, "output", "o", "text", "Output format: 'text' (default) or 'json' (mutually exclusive with --format)")
	cmd.MarkFlagsMutuallyExclusive("format", "output")

	cmd.Version = fmt.Sprintf("%s built at %s by %s with %s",
		version, buildTime, builder, goversion)
	cmd.SetVersionTemplate("{{.Name}} {{.Version}}\n")

	cmd.AddCommand(&cobra.Command{
		Use:   "list-rules",
		Short: "List registered rules",
		Run: func(cmd *cobra.Command, args []string) {
			cfg := loadConfig(cmd)
			listRules(cmd.OutOrStdout(), cfg)
		},
	})

	return cmd
}

// configFlagProvided reports whether --config was passed explicitly, in which
// case the default config file lookup is skipped.
func configFlagProvided(cmd *cobra.Command) bool {
	flag := cmd.Root().PersistentFlags().Lookup("config")
	return flag != nil && flag.Changed
}

// findConfigFile returns the first configuration file found under one of
// defaultConfigNames, looking in dir first and in home second, so a
// project-local file always wins over a global one. It returns an empty string
// when no candidate exists.
func findConfigFile(dir, home string) string {
	for _, name := range defaultConfigNames {
		candidate := filepath.Join(dir, name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}

	for _, name := range defaultConfigNames {
		candidate := filepath.Join(home, name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}

	return ""
}

func loadConfig(cmd *cobra.Command) *config.Config {
	if debug {
		logger.SetLogLevel(logger.DebugLevel)
	}

	path := cfgPath
	if !configFlagProvided(cmd) {
		path = findConfigFile(".", os.Getenv("HOME"))
		if path == "" {
			path = defaultConfigNames[0]
		}
	}

	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			home := os.Getenv("HOME")
			path = filepath.Join(home, defaultConfigNames[0])
		} else {
			logger.Error(fmt.Sprintf("error accessing config file %q: %v", path, err))
			return &config.Config{}
		}
	}

	cfg, cfgError := config.NewConfigFromFile(path)
	if cfgError != nil {
		logger.Info(fmt.Sprintf("Unable to parse config file %q, running with defaults", path))
		return &config.Config{}
	}

	logger.Debug(fmt.Sprintf("Using configuration file: %q", path))
	if debug {
		if iniFile := cfg.Ini(); iniFile != nil {
			var buf bytes.Buffer
			if _, err := iniFile.WriteTo(&buf); err == nil {
				logger.Debug(fmt.Sprintf("Parsed configuration:\n%s", buf.String()))
			}
		}
	}

	return cfg
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func runCheckmake(cmd *cobra.Command, makefiles []string) error {
	cfg := loadConfig(cmd)
	logger.Debug(fmt.Sprintf("Makefiles passed: %q", makefiles))

	var violations rules.RuleViolationList
	for _, mkf := range makefiles {
		logger.Info(fmt.Sprintf("Parsing file %q", mkf))
		makefile, parseErr := parser.Parse(mkf)
		if parseErr != nil {
			return fmt.Errorf("failed to parse %q: %w", mkf, parseErr)
		}
		violations = append(violations, validator.Validate(makefile, cfg)...)
	}

	var formatter formatters.Formatter
	var err error

	// Priority: format flag > output flag > config format > default
	if format != "" {
		formatter, err = formatters.NewCustomFormatter(format)
	} else {
		// Use output flag if specified, otherwise check config
		outputMode := strings.ToLower(output)
		if outputMode == "" {
			if o, oerr := cfg.GetConfigValue("output"); oerr == nil {
				outputMode = strings.ToLower(o)
			} else {
				outputMode = "text" // default
			}
		}

		switch outputMode {
		case "json":
			formatter = formatters.NewJSONFormatter()
		case "text":
			if format != "" {
				formatter, err = formatters.NewCustomFormatter(format)
			} else if f, ferr := cfg.GetConfigValue("format"); ferr == nil {
				formatter, err = formatters.NewCustomFormatter(f)
			} else {
				formatter = formatters.NewDefaultFormatter()
			}
		default:
			return fmt.Errorf("invalid output format: %q (supported: text, json)", outputMode)
		}
		logger.Debug(fmt.Sprintf("Using output mode: %s", outputMode))
	}
	if err != nil {
		logger.Error(fmt.Sprintf("Unable to create formatter: %q", err.Error()))
		return err
	}

	// Output
	if len(violations) > 0 {
		formatter.Format(violations)
		return fmt.Errorf("violations found (%d)", len(violations))
	}

	return nil
}

func listRules(w io.Writer, cfg *config.Config) {
	rulesSorted := rules.GetRulesSorted()
	data := make([][]string, len(rulesSorted))

	for i, rule := range rulesSorted {
		cfgForRule := cfg.GetRuleConfig(rule.Name())
		data[i] = []string{
			rule.Name(),
			rule.Description(cfgForRule),
		}
	}

	table := tablewriter.NewTable(w,
		tablewriter.WithRendition(tw.Rendition{
			Borders: tw.BorderNone,
			Symbols: tw.NewSymbols(tw.StyleNone),
			Settings: tw.Settings{
				Lines:      tw.LinesNone,
				Separators: tw.SeparatorsNone,
			},
		}),
		tablewriter.WithRowAutoWrap(tw.WrapNormal),
		tablewriter.WithMaxWidth(72),
	)
	table.Header("Name", "Description")

	if err := table.Bulk(data); err != nil {
		log.Fatalf("Bulk append failed: %v", err)
	}
	table.Render()
}
