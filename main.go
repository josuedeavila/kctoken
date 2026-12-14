// kctoken stores Keycloak confidential clients and hands out
// client_credentials access tokens: clipboard, command environment or stdout.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/josuedeavila/kctoken/internal/app"
	"github.com/josuedeavila/kctoken/internal/clip"
	"github.com/josuedeavila/kctoken/internal/guard"
	"github.com/josuedeavila/kctoken/internal/jwt"
	"github.com/josuedeavila/kctoken/internal/request"
	"github.com/josuedeavila/kctoken/internal/store"
	"github.com/josuedeavila/kctoken/internal/tui"
)

const defaultClearAfter = 45 * time.Second

const usage = `kctoken: clients do Keycloak e tokens client_credentials

Uso:
  kctoken [-clear-after 45s]                   abre a TUI
  kctoken get [flags] <client>                 copia o token para o clipboard
  kctoken exec [flags] <client> -- <comando>   roda o comando com o token em $TOKEN
  kctoken request [flags] <client> <método> <url>
                                               chama a API com o token; métodos que
                                               não são GET/HEAD/OPTIONS pedem confirmação
  kctoken claims [-fresh] <client>             mostra o payload do token (JSON)
  kctoken list [-q]                            lista os clients (-q: só os nomes)
  kctoken completion bash|zsh                  script de autocompletar
  kctoken guard                                hook PreToolUse do Claude Code (veja o README)

<client> é o nome, ou <ambiente>/<nome> se houver nomes repetidos.
O token fica em cache no keyring até faltar 1 min para expirar.

Flags:
  -fresh        ignora o cache e pede um token novo
  -clear-after  get/TUI: tempo até limpar o clipboard (0 desativa; padrão 45s)
  -print        get: escreve o token no stdout em vez de copiar
  -env NOME     exec: variável que recebe o token (padrão TOKEN)
  -d CORPO      request: corpo (@arquivo lê de um arquivo, @- do stdin)
  -H "N: v"     request: header extra (pode repetir)
  -yes          request: confirma sem perguntar (scripts)

Exemplo:
  kctoken exec core -- sh -c 'curl -H "Authorization: Bearer $TOKEN" https://...'
`

// exitCode makes main exit with a code without printing anything.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func main() {
	err := run(os.Args[1:])
	var code exitCode
	switch {
	case err == nil:
	case errors.As(err, &code):
		os.Exit(int(code))
	case errors.Is(err, flag.ErrHelp):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "kctoken:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "get":
			return runGet(args[1:])
		case "exec":
			return runExec(args[1:])
		case "claims":
			return runClaims(args[1:])
		case "request":
			return runRequest(args[1:])
		case "guard":
			return guard.Hook(os.Stdin, os.Stdout)
		case "list":
			return runList(args[1:])
		case "completion":
			return runCompletion(args[1:])
		case "help":
			fmt.Print(usage)
			return nil
		case clip.ClearerCommand:
			return clip.RunClearer(args[1:])
		}
	}

	fs := newFlagSet("kctoken")
	clearAfter := fs.Duration("clear-after", defaultClearAfter, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("comando desconhecido %q (veja kctoken help)", fs.Arg(0))
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(tui.New(s, tui.Options{ClearAfter: *clearAfter})).Run()
	return err
}

func runGet(args []string) error {
	fs := newFlagSet("get")
	printOnly := fs.Bool("print", false, "")
	fresh := fs.Bool("fresh", false, "")
	clearAfter := fs.Duration("clear-after", defaultClearAfter, "")
	ref, err := parseOneRef(fs, args, "kctoken get [-print] [-fresh] [-clear-after 45s] <client>")
	if err != nil {
		return err
	}
	c, tok, err := token(ref, *fresh)
	if err != nil {
		return err
	}

	if *printOnly {
		fmt.Println(tok.AccessToken)
		return nil
	}
	msg := fmt.Sprintf("token de %s copiado (%s)", c.Name, tok.Describe())
	switch err := clip.Copy(tok.AccessToken); {
	case err != nil:
		// No native clipboard (e.g. over SSH): ask the terminal via OSC52.
		if err := clip.CopyOSC52(tok.AccessToken); err != nil {
			return fmt.Errorf("copiar para o clipboard: %w (use -print)", err)
		}
		msg = fmt.Sprintf("token de %s enviado via OSC52, sem limpeza automática (%s)", c.Name, tok.Describe())
	case *clearAfter > 0:
		if err := clip.ScheduleClear(tok.AccessToken, *clearAfter); err != nil {
			msg += "; limpeza automática falhou: " + err.Error()
		} else {
			msg += fmt.Sprintf("; clipboard limpo em %s", *clearAfter)
		}
	}
	fmt.Fprintln(os.Stderr, msg)
	return nil
}

func runExec(args []string) error {
	const use = "kctoken exec [-fresh] [-env TOKEN] <client> -- <comando> [args...]"
	fs := newFlagSet("exec")
	fresh := fs.Bool("fresh", false, "")
	envName := fs.String("env", "TOKEN", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return errors.New("uso: " + use)
	}
	ref, rest := rest[0], rest[1:]
	// Flags may also sit between the client and "--".
	if i := slices.Index(rest, "--"); i >= 0 {
		if err := fs.Parse(rest[:i]); err != nil {
			return err
		}
		if fs.NArg() > 0 {
			return errors.New("uso: " + use)
		}
		rest = rest[i+1:]
	}
	if len(rest) == 0 {
		return errors.New("informe o comando depois de --; uso: " + use)
	}
	if *envName == "" {
		return errors.New("-env não pode ser vazio")
	}

	_, tok, err := token(ref, *fresh)
	if err != nil {
		return err
	}

	cmd := exec.Command(rest[0], rest[1:]...)
	cmd.Env = append(os.Environ(), *envName+"="+tok.AccessToken)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	// Ctrl+C reaches the child through the terminal; we just wait for it.
	// (Notify instead of Ignore: an ignored signal would be inherited.)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	err = cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitCode(exitErr.ExitCode())
	}
	return err
}

func runClaims(args []string) error {
	fs := newFlagSet("claims")
	fresh := fs.Bool("fresh", false, "")
	ref, err := parseOneRef(fs, args, "kctoken claims [-fresh] <client>")
	if err != nil {
		return err
	}
	_, tok, err := token(ref, *fresh)
	if err != nil {
		return err
	}
	claims, err := jwt.Claims(tok.AccessToken)
	if err != nil {
		return err
	}
	fmt.Println(jwt.Pretty(claims))
	return nil
}

type headerFlags []string

func (h *headerFlags) String() string     { return strings.Join(*h, ", ") }
func (h *headerFlags) Set(v string) error { *h = append(*h, v); return nil }

func runRequest(args []string) error {
	const use = "kctoken request [-d corpo] [-H 'Nome: valor'] [-yes] [-fresh] <client> <método> <url>"
	fs := newFlagSet("request")
	data := fs.String("d", "", "")
	yes := fs.Bool("yes", false, "")
	fresh := fs.Bool("fresh", false, "")
	var headers headerFlags
	fs.Var(&headers, "H", "")
	pos, err := parsePositional(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 3 {
		return errors.New("uso: " + use)
	}

	r := request.Request{Method: strings.ToUpper(pos[1]), URL: pos[2], Header: http.Header{}}
	for _, h := range headers {
		name, value, err := request.ParseHeader(h)
		if err != nil {
			return err
		}
		r.Header.Add(name, value)
	}
	if err := r.Validate(); err != nil {
		return err
	}
	var hasBody bool
	fs.Visit(func(f *flag.Flag) { hasBody = hasBody || f.Name == "d" })
	if hasBody {
		if r.Body, err = readBody(*data); err != nil {
			return err
		}
	}

	s, err := openStore()
	if err != nil {
		return err
	}
	c, err := s.Find(pos[0])
	if err != nil {
		return err
	}
	// Confirm before the token even exists.
	if !request.Safe(r.Method) && !*yes {
		prompt := fmt.Sprintf("%s %s com o token de %s (client %s, realm %s", r.Method, r.URL, s.Ref(c), c.ClientID, c.Realm)
		if r.Body != nil {
			prompt += fmt.Sprintf(", corpo de %d bytes", len(r.Body))
		}
		if err := confirm(prompt + ")?"); err != nil {
			return err
		}
	}

	tok, err := app.GetToken(context.Background(), s, c, *fresh)
	if err != nil {
		return err
	}
	resp, err := request.Do(context.Background(), r, tok.AccessToken, os.Stdout)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	fmt.Fprintf(os.Stderr, "HTTP %s\n", resp.Status)
	return nil
}

// readBody reads -d: literal text, @file or @- (stdin).
func readBody(v string) ([]byte, error) {
	switch {
	case v == "@-":
		return io.ReadAll(os.Stdin)
	case strings.HasPrefix(v, "@"):
		return os.ReadFile(v[1:])
	}
	return []byte(v), nil
}

// confirm asks on the terminal, never on stdin (it may carry the body).
// Without a terminal (scripts, agents) the call is refused: pass -yes.
func confirm(prompt string) error {
	fi, err := os.Stderr.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return errors.New("confirmação necessária e não há terminal; confirme passando -yes")
	}
	ttyPath := "/dev/tty"
	if runtime.GOOS == "windows" {
		ttyPath = "CONIN$"
	}
	tty, err := os.Open(ttyPath)
	if err != nil {
		return fmt.Errorf("confirmação necessária e o terminal não pôde ser aberto (%w); confirme passando -yes", err)
	}
	defer tty.Close()
	fmt.Fprint(os.Stderr, prompt+" [y/N] ")
	answer, _ := bufio.NewReader(tty).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "s", "yes", "sim":
		return nil
	}
	return errors.New("cancelado")
}

func runList(args []string) error {
	fs := newFlagSet("list")
	quiet := fs.Bool("q", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	clients := s.List()
	if *quiet {
		for _, c := range clients {
			fmt.Println(s.Ref(c))
		}
		return nil
	}
	if len(clients) == 0 {
		fmt.Fprintln(os.Stderr, "nenhum client salvo; rode kctoken para adicionar")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CLIENT\tAMBIENTE\tCLIENT ID\tREALM\tURL")
	for _, c := range clients {
		env := c.Env
		if env == "" {
			env = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Ref(c), env, c.ClientID, c.Realm, c.BaseURL)
	}
	return w.Flush()
}

func runCompletion(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: kctoken completion bash|zsh")
	}
	switch args[0] {
	case "bash":
		_, _ = io.WriteString(os.Stdout, bashCompletion)
	case "zsh":
		_, _ = io.WriteString(os.Stdout, zshCompletion)
	default:
		return fmt.Errorf("shell %q não suportado (bash ou zsh)", args[0])
	}
	return nil
}

// parseOneRef parses flags placed before or after a single client reference.
func parseOneRef(fs *flag.FlagSet, args []string, use string) (string, error) {
	pos, err := parsePositional(fs, args)
	if err != nil {
		return "", err
	}
	switch len(pos) {
	case 0:
		return "", errors.New("uso: " + use)
	case 1:
		return pos[0], nil
	}
	return "", errors.New("informe um único client (use aspas se o nome tiver espaço)")
}

// parsePositional parses flags placed anywhere among the positional args.
func parsePositional(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos, args = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
}

func token(ref string, fresh bool) (store.Client, app.Token, error) {
	s, err := openStore()
	if err != nil {
		return store.Client{}, app.Token{}, err
	}
	c, err := s.Find(ref)
	if err != nil {
		return store.Client{}, app.Token{}, err
	}
	tok, err := app.GetToken(context.Background(), s, c, fresh)
	return c, tok, err
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	return fs
}

func openStore() (*store.Store, error) {
	path, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	return store.Open(path, store.Keyring{})
}
