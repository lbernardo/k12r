package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/cli"
)

func cliCommands() []*cobra.Command {
	var kubeconfig string
	paths := func() (cli.Paths, error) { return cli.DefaultPaths() }

	var server, caFile string
	var noBrowser bool
	login := &cobra.Command{
		Use:   "login",
		Short: "Sign in through the browser and get a client certificate",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if server == "" {
				if cfg, err := cli.LoadConfig(p); err == nil {
					server = cfg.Server
				}
			}
			if server == "" {
				return errors.New("no server configured: run `k12r init` or pass --server")
			}
			opts := cli.LoginOptions{Server: server, CAFile: caFile, Paths: p, Out: cmd.ErrOrStderr()}
			if !noBrowser {
				opts.OpenBrowser = openBrowser
			}
			cfg, err := cli.Login(cmd.Context(), opts)
			if err != nil {
				return err
			}
			expires := cfg.ExpiresAt.Local().Format("2006-01-02 15:04")
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s; certificate valid until %s\n", cfg.Username, expires)
			return nil
		},
	}
	login.Flags().StringVar(&server, "server", "", "k12r URL, e.g. https://k12r.example.com")
	login.Flags().StringVar(&caFile, "ca-file", "", "CA bundle that verifies the server (default: the one saved by `k12r init`, else the system roots)")
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the login URL")

	var initServer, initCAFile string
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Save the default k12r server and its CA certificate",
		Long: `Save the k12r server URL and the CA that verifies it, so that later commands
need no flags. Without flags it asks for both. It does not sign in: run
` + "`k12r login`" + ` afterwards.`,
		Example: `  k12r init
  k12r init --server https://k12r.example.com --ca-file k12r-ca.crt`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			current, _ := cli.LoadConfig(p)
			_, statErr := os.Stat(p.ServerCA())
			hasCA := statErr == nil

			opts := cli.InitOptions{Server: initServer, KeepCA: true}
			flagged := cmd.Flags().Changed("server") || cmd.Flags().Changed("ca-file")
			caPath := initCAFile
			if !flagged {
				in := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr())
				if opts.Server, err = in.line("Server URL", current.Server); err != nil {
					return err
				}
				caHint := "Enter uses the system roots"
				if hasCA {
					caHint = `Enter keeps the stored CA, "none" uses the system roots`
				}
				if caPath, err = in.line("CA file ("+caHint+")", ""); err != nil {
					return err
				}
				opts.KeepCA = hasCA && caPath == ""
				if caPath == "none" {
					caPath = ""
				}
			} else if opts.Server == "" {
				opts.Server = current.Server
			}
			if caPath != "" {
				if opts.CA, err = os.ReadFile(expandHome(caPath)); err != nil {
					return fmt.Errorf("CA file: %w", err)
				}
				opts.KeepCA = false
			}
			cfg, err := cli.Init(p, opts)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Saved server %s in %s\n", cfg.Server, p.Dir)
			if _, err := os.Stat(p.ServerCA()); err == nil {
				_, _ = fmt.Fprintf(out, "Saved CA certificate %s\n", p.ServerCA())
			} else {
				_, _ = fmt.Fprintln(out, "No CA stored: the system roots verify the server")
			}
			_, _ = fmt.Fprintln(out, "Next: k12r login")
			return nil
		},
	}
	initCmd.Flags().StringVar(&initServer, "server", "", "k12r URL, e.g. https://k12r.example.com")
	initCmd.Flags().StringVar(&initCAFile, "ca-file", "", "CA bundle that verifies the server (default: keep the stored one, else the system roots)")

	clusters := &cobra.Command{
		Use:   "clusters",
		Short: "List the clusters you can access",
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, err := newAPI(paths)
			if err != nil {
				return err
			}
			items, err := api.Clusters(cmd.Context())
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tSTATUS\tDISPLAY NAME")
			for _, c := range items {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, c.Phase, c.DisplayName)
			}
			return tw.Flush()
		},
	}

	use := &cobra.Command{
		Use:   "use <cluster>",
		Short: "Add the cluster to your kubeconfig and switch to it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			api, cfg, err := cli.NewAPI(p)
			if err != nil {
				return err
			}
			items, err := api.Clusters(cmd.Context())
			if err != nil {
				return err
			}
			for _, c := range items {
				if c.Name == args[0] {
					name, err := cli.UseCluster(kubeconfig, p, cfg, c)
					if err != nil {
						return err
					}
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Switched to context %q\n", name)
					return nil
				}
			}
			return fmt.Errorf("cluster %q not found or not accessible: see `k12r clusters`", args[0])
		},
	}

	logout := &cobra.Command{
		Use:   "logout",
		Short: "Remove your certificate and the k12r kubeconfig entries",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			if err := cli.Logout(p, kubeconfig); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Logged out")
			return nil
		},
	}

	passwd := &cobra.Command{
		Use:   "passwd",
		Short: "Change your local password",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := paths()
			if err != nil {
				return err
			}
			api, cfg, err := cli.NewAPI(p)
			if err != nil {
				return err
			}
			in := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr())
			current, err := in.secret("Current password: ")
			if err != nil {
				return err
			}
			next, err := in.newPassword()
			if err != nil {
				return err
			}
			change := apitypes.PasswordChange{Password: next, CurrentPassword: current}
			if err := api.SetPassword(cmd.Context(), cfg.Username, change); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Password changed")
			return nil
		},
	}

	setPassword := &cobra.Command{
		Use:   "set-password <user>",
		Short: "Set a local user's password (admins only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := newAPI(paths)
			if err != nil {
				return err
			}
			next, err := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr()).newPassword()
			if err != nil {
				return err
			}
			if err := api.SetPassword(cmd.Context(), args[0], apitypes.PasswordChange{Password: next}); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Password set for %s\n", args[0])
			return nil
		},
	}
	admin := &cobra.Command{Use: "admin", Short: "Administrative commands"}
	admin.AddCommand(setPassword)

	cmds := []*cobra.Command{initCmd, login, clusters, use, logout, passwd, admin}
	for _, c := range []*cobra.Command{use, logout} {
		c.Flags().StringVar(&kubeconfig, "kubeconfig", "", "kubeconfig file (default: $KUBECONFIG or ~/.kube/config)")
	}
	return cmds
}

func newAPI(paths func() (cli.Paths, error)) (*cli.API, error) {
	p, err := paths()
	if err != nil {
		return nil, err
	}
	api, _, err := cli.NewAPI(p)
	return api, err
}

// prompter reads passwords from the terminal without echo, or one per line
// from stdin when it is not a terminal (scripts, tests).
type prompter struct {
	in    io.Reader
	lines *bufio.Scanner
	out   io.Writer
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: in, lines: bufio.NewScanner(in), out: out}
}

func (p *prompter) secret(prompt string) (string, error) {
	if f, ok := p.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		_, _ = fmt.Fprint(p.out, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(p.out)
		return string(b), err
	}
	if !p.lines.Scan() {
		if err := p.lines.Err(); err != nil {
			return "", err
		}
		return "", io.ErrUnexpectedEOF
	}
	return strings.TrimRight(p.lines.Text(), "\r"), nil
}

// line asks for one line of plain text; an empty answer returns def.
func (p *prompter) line(label, def string) (string, error) {
	if def != "" {
		label += " [" + def + "]"
	}
	_, _ = fmt.Fprint(p.out, label+": ")
	if !p.lines.Scan() {
		if err := p.lines.Err(); err != nil {
			return "", err
		}
		return "", io.ErrUnexpectedEOF
	}
	if v := strings.TrimSpace(p.lines.Text()); v != "" {
		return v, nil
	}
	return def, nil
}

// expandHome turns a leading ~/ into the home directory.
func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

func (p *prompter) newPassword() (string, error) {
	first, err := p.secret("New password: ")
	if err != nil {
		return "", err
	}
	again, err := p.secret("Repeat new password: ")
	if err != nil {
		return "", err
	}
	if first != again {
		return "", errors.New("passwords do not match")
	}
	return first, nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(context.Background(), "open", url)
	case "windows":
		cmd = exec.CommandContext(context.Background(), "rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.CommandContext(context.Background(), "xdg-open", url)
	}
	return cmd.Start()
}
