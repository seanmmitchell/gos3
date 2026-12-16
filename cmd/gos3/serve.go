package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/seanmmitchell/gos3/internal/config"
	"github.com/seanmmitchell/gos3/internal/server"
	"github.com/seanmmitchell/gos3/internal/version"
)

// configFlags are the flags that override configuration keys (shared by
// serve and config print).
type configFlags struct {
	fs         *flag.FlagSet
	configPath string
	keys       map[string]string                // flag name -> config key
	values     map[string]func() (string, bool) // flag name -> override value (ok=false: skip)
}

// listFlag is a repeatable string flag; each value may also be a
// comma-separated list.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

// addConfigFlags registers the configuration flags on fs.
func addConfigFlags(fs *flag.FlagSet) *configFlags {
	c := &configFlags{fs: fs, keys: map[string]string{}, values: map[string]func() (string, bool){}}
	fs.StringVar(&c.configPath, "config", "", "JSON or YAML configuration file (env GOS3_CONFIG)")

	str := func(name, key, usage string) {
		p := fs.String(name, "", usage)
		c.keys[name] = key
		c.values[name] = func() (string, bool) { return *p, true }
	}
	list := func(name, key, usage string) {
		var l listFlag
		fs.Var(&l, name, usage)
		c.keys[name] = key
		c.values[name] = func() (string, bool) { return strings.Join(l, ","), true }
	}
	boolean := func(name, key string, invert bool, usage string) {
		p := fs.Bool(name, false, usage)
		c.keys[name] = key
		c.values[name] = func() (string, bool) { return strconv.FormatBool(*p != invert), true }
	}

	str("address", "server.address", "listen address [host]:port (default \":9000\")")
	str("data", "storage.path", "data directory (default \"./data\"; memory and s3 backends: system state only, none = ephemeral)")
	str("backend", "storage.backend", "storage backend: fs, memory or s3 (default fs; s3 is configured by storage.s3 / GOS3_S3_*)")
	str("name", "server.name", "server name shown in the UI and discovery (default: host name)")
	str("region", "server.region", "region reported to clients (default us-east-1)")
	str("public-url", "server.public_url", "externally reachable base URL, e.g. https://s3.example.com")
	list("domain", "server.domains", "virtual-host domain (repeatable): <bucket>.<domain> addresses a bucket")
	list("allowed-host", "server.allowed_hosts", "extra host name clients use to reach the server (repeatable; \"*.example.com\" wildcards, \"*\" = no Host check)")
	str("tls-cert", "server.tls_cert", "TLS certificate file (PEM); enables HTTPS together with --tls-key")
	str("tls-key", "server.tls_key", "TLS private key file (PEM)")
	list("cors-origin", "cors.allowed_origins", "allowed CORS origin (repeatable; default \"*\")")
	list("seed", "discovery.seeds", "discovery seed base URL (repeatable), e.g. http://nas:9000")
	boolean("no-ui", "ui.enabled", true, "disable the embedded web UI")
	boolean("no-admin", "admin.enabled", true, "disable the management API, embedded UI, and saved UI settings")
	boolean("no-discovery", "discovery.enabled", true, "disable discovery (mDNS, beacon, seeds, DNS SRV)")
	str("log-level", "logging.level", "log level: debug, info, warn or error (default info)")
	str("log-format", "logging.format", "log format: text or json (default text)")
	boolean("fsync", "storage.fsync_data", false, "fsync object data on commit (default true; --fsync=false is faster but less durable)")
	return c
}

// overrides returns the config overrides of the flags that were set.
func (c *configFlags) overrides() []config.Override {
	var out []config.Override
	c.fs.Visit(func(f *flag.Flag) {
		key, ok := c.keys[f.Name]
		if !ok {
			return
		}
		if v, ok := c.values[f.Name](); ok {
			out = append(out, config.Override{Key: key, Value: v})
		}
	})
	return out
}

// load loads and validates the configuration with the flag overrides.
func (c *configFlags) load() (config.Config, error) {
	cfg, err := config.Load(c.configPath, c.overrides()...)
	if err != nil {
		return config.Config{}, err
	}
	return cfg, cfg.Validate()
}

// onServerReady is a test hook called once the server listens.
var onServerReady func(*server.Server)

func cmdServe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return serveWithTerminal(ctx, args, stdout, stderr, isTerminal(stderr))
}

func serveWithTerminal(ctx context.Context, args []string, stdout, stderr io.Writer, terminal bool) error {
	fs := newFlagSet("serve", "gos3 [serve|server] [flags] [data]", stderr)
	cf := addConfigFlags(fs)
	quiet := fs.Bool("quiet", false, "suppress the startup banner")
	jsonLog := fs.Bool("json", false, "use JSON logging (alias for --log-format json)")
	certsDir := fs.String("certs-dir", "", "TLS directory containing public.crt and private.key")
	consoleAddress := fs.String("console-address", "", "unsupported: UI uses the S3 listener at /_gos3/ui/")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: gos3 [serve|server] [flags] [data]\n\nRuns the S3 server. Flags override the JSON/YAML config file and GOS3_* variables\n(see \"gos3 config env\"); root credentials are only read from the\nenvironment or the config file.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := parseServerFlags(fs, args); err != nil {
		return err
	}
	if *consoleAddress != "" {
		return fmt.Errorf("--console-address is not supported: gos3 serves the UI on --address at /_gos3/ui/; remove this flag or use --no-ui")
	}
	if *jsonLog {
		if err := fs.Set("log-format", "json"); err != nil {
			return err
		}
	}
	if *certsDir != "" {
		if fs.Lookup("tls-cert").Value.String() != "" || fs.Lookup("tls-key").Value.String() != "" {
			return fmt.Errorf("use either --certs-dir or --tls-cert/--tls-key, not both")
		}
		if err := fs.Set("tls-cert", filepath.Join(*certsDir, "public.crt")); err != nil {
			return err
		}
		if err := fs.Set("tls-key", filepath.Join(*certsDir, "private.key")); err != nil {
			return err
		}
	}
	cfg, err := cf.load()
	if err != nil {
		return err
	}

	logger, ctl := server.NewLogger(stderr, cfg.Logging.Level, cfg.Logging.Format)
	slog.SetDefault(logger)
	logger.Info("starting " + version.String())

	srv, err := server.New(cfg, logger, server.WithLogControl(ctl))
	if err != nil {
		return err
	}
	// A generated secret key is shown only on a terminal: anything else
	// (docker, journald, Kubernetes) collects and keeps the output.
	showSecret := !ctl.JSON() && !*quiet && terminal
	credsFile := srv.RootCredentialsFile()
	if srv.CredentialsSource() == config.CredentialsEphemeral && !showSecret {
		f, err := writeEphemeralCredentials(srv)
		if err != nil {
			_ = srv.Close()
			return err
		}
		defer os.Remove(f)
		credsFile = f
		// This one-time path is required even if ordinary warnings are filtered.
		format, field := "text", "file"
		if ctl.JSON() {
			format, field = "json", "credentialsFile"
		}
		notice, _ := server.NewLogger(stderr, "warn", format)
		notice.Warn("root credentials: the temporary keys were written to a private file, deleted on exit", field, f)
	}
	go func() {
		select {
		case <-srv.Ready():
		case <-ctx.Done():
			return
		}
		if ctl.JSON() {
			info := srv.Info()
			logger.Info("gos3 ready", "url", srv.URL(), "endpoints", info.Endpoints.All, "ui", info.Endpoints.UI,
				"backend", srv.BackendName(), "data", srv.DataPath(), "credentials", srv.CredentialsSource(),
				"credentialsFile", credsFile, "jobsDir", srv.JobsDir(), "jobsWorkers", srv.JobsWorkers())
		} else if !*quiet {
			printBanner(stderr, srv, showSecret, credsFile)
		}
		if onServerReady != nil {
			onServerReady(srv)
		}
	}()
	return srv.Run(ctx)
}

// isTerminal excludes character devices such as NUL and /dev/null.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && terminalFD(f)
}

// writeEphemeralCredentials writes the root credentials of a server
// without a data directory to a new private file (mode 0600, or an
// owner-only ACL on Windows) in the temporary directory and returns its
// path. Without a terminal it is the only place the temporary secret key
// can be read from.
func writeEphemeralCredentials(srv *server.Server) (string, error) {
	f, err := os.CreateTemp("", "gos3-root-credentials-*.json")
	if err != nil {
		return "", fmt.Errorf("writing the temporary root credentials: %w", err)
	}
	path := f.Name()
	_ = f.Close()
	ak, sk := srv.RootCredentials()
	data, _ := json.MarshalIndent(map[string]string{"accessKey": ak, "secretKey": sk}, "", "  ")
	if err := config.WriteFileAtomic(path, append(data, '\n'), 0o600); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("writing the temporary root credentials: %w", err)
	}
	return path, nil
}

// printBanner prints the human-friendly startup summary. A generated
// secret key is printed only with showSecret (the output is a terminal);
// otherwise the banner points to credsFile.
func printBanner(w io.Writer, srv *server.Server, showSecret bool, credsFile string) {
	info := srv.Info()
	local := srv.URL()
	ak, sk := srv.RootCredentials()

	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintf(&b, "\n  %s — S3-compatible object storage\n\n", version.String())
	urls := []string{local}
	for _, u := range info.Endpoints.All {
		if u != local {
			urls = append(urls, u)
		}
	}
	fmt.Fprintf(tw, "  S3 endpoint\t%s\n", urls[0])
	for _, u := range urls[1:] {
		fmt.Fprintf(tw, "  \t%s\n", u)
	}
	if srv.UIEnabled() {
		ui := local + "/_gos3/ui/"
		if !srv.UIBuilt() {
			ui += "  (placeholder: UI not built, run make build)"
		}
		fmt.Fprintf(tw, "  Web UI\t%s\n", ui)
	} else {
		fmt.Fprintf(tw, "  Web UI\tdisabled\n")
	}
	if info.Endpoints.Admin != "" {
		fmt.Fprintf(tw, "  Admin API\t%s/_gos3/admin/v1\n", local)
	}
	fmt.Fprintf(tw, "  Region\t%s\n", info.Region)
	fmt.Fprintf(tw, "  Storage\t%s\n", storageSummary(srv.BackendName(), srv.DataPath(), srv.Config().Storage.S3))
	fmt.Fprintf(tw, "  Jobs\t%s\n", jobsSummary(srv.JobsWorkers(), srv.JobsDir()))
	fmt.Fprintf(tw, "  Access key\t%s\n", ak)
	switch srv.CredentialsSource() {
	case config.CredentialsConfigured:
		fmt.Fprintf(tw, "  Secret key\t(from the configuration / environment)\n")
	case config.CredentialsStored:
		fmt.Fprintf(tw, "  Secret key\t(generated earlier, stored in %s)\n", srv.RootCredentialsFile())
	case config.CredentialsGenerated:
		if showSecret {
			fmt.Fprintf(tw, "  Secret key\t%s\n", sk)
			fmt.Fprintf(tw, "  \t(generated now, stored in %s; set GOS3_ROOT_ACCESS_KEY/GOS3_ROOT_SECRET_KEY to choose your own)\n", credsFile)
		} else {
			fmt.Fprintf(tw, "  Secret key\t(generated now, stored in %s; not shown: the output is not a terminal)\n", credsFile)
		}
	case config.CredentialsEphemeral:
		if showSecret {
			fmt.Fprintf(tw, "  Secret key\t%s\n", sk)
			fmt.Fprintf(tw, "  \t(temporary: valid until this process exits)\n")
		} else {
			fmt.Fprintf(tw, "  Secret key\t(temporary, in %s until this process exits; not shown: the output is not a terminal)\n", credsFile)
		}
	}
	_ = tw.Flush()
	b.WriteString("\n  Press Ctrl-C to stop.\n\n")
	_, _ = io.WriteString(w, b.String())
}

// jobsSummary describes the background jobs for the banner: how many run
// at once and where they are kept.
func jobsSummary(workers int, dir string) string {
	n := fmt.Sprintf("%d at once", workers)
	if dir == "" {
		return n + ", kept in memory (lost on exit)"
	}
	return n + ", state in " + dir
}

// storageSummary describes the default backing for the banner: its
// backend, where its data lives and where system state is kept. For an s3
// backing that is the service, its home (or, without one, the directory
// holding its records) and the kind of new buckets.
func storageSummary(backend, dataPath string, s3 *config.S3Config) string {
	switch {
	case backend == config.BackendFS:
		return "fs at " + dataPath
	case backend == config.BackendS3:
		where := "s3"
		if s3 != nil {
			kind := "default kind " + s3.EffectiveDefaultKind()
			switch {
			case s3.HasHome():
				where = "s3 at " + s3.Endpoint + " home " + s3.HomeBucket + "/" + s3.HomePrefix + " (" + kind + ")"
			case dataPath != "":
				dir := server.S3RecordsDir(filepath.Join(dataPath, config.SystemDirName), config.DefaultBackingName)
				where = "s3 at " + s3.Endpoint + " (records in " + dir + "; " + kind + ")"
			default:
				where = "s3 at " + s3.Endpoint + " (" + kind + ")"
			}
		}
		if dataPath != "" {
			return where + "; system state in " + dataPath
		}
		return where + "; system state ephemeral (IAM users, settings, placements and live backings are lost on exit)"
	case dataPath != "":
		return "memory (ephemeral objects; system state in " + dataPath + ")"
	default:
		return "memory (ephemeral: everything is lost on exit)"
	}
}
