package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/k12r/k12r/internal/apitypes"
	"github.com/k12r/k12r/internal/cli"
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
				return errors.New("--server is required on the first login")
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
	login.Flags().StringVar(&caFile, "ca-file", "", "CA bundle that verifies the server (default: system roots)")
	login.Flags().BoolVar(&noBrowser, "no-browser", false, "only print the login URL")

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

	cmds := []*cobra.Command{login, clusters, use, logout, passwd, admin}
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
