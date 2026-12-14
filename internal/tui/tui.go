// Package tui is the Bubble Tea interface of kctoken.
package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/josuedeavila/kctoken/internal/app"
	"github.com/josuedeavila/kctoken/internal/clip"
	"github.com/josuedeavila/kctoken/internal/jwt"
	"github.com/josuedeavila/kctoken/internal/keycloak"
	"github.com/josuedeavila/kctoken/internal/store"
)

type screen int

const (
	screenList screen = iota
	screenForm
	screenConfirmDelete
	screenConfirmSave
	screenInspect
)

type formMode int

const (
	formNew formMode = iota
	formEdit
	formClone
)

var (
	okStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#04B575"))
	errStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5F87"))
	mutedStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#777777"))
	labelStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#7D56F4")).Bold(true)
	titleStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFDF5")).Background(lipgloss.Color("#7D56F4")).Padding(0, 1)
	statusStyle  = lipgloss.NewStyle().Padding(0, 2)
	changedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFB86C")).Bold(true)
	dialogStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#FF5F87")).Padding(1, 3).Margin(1, 2)
	saveDialogStyle = dialogStyle.BorderForeground(lipgloss.Color("#7D56F4"))
)

type keyMap struct {
	Token, Fresh, Inspect, Add, Edit, Clone, Delete, Back, Tab key.Binding
}

var keys = keyMap{
	Token:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "copiar token")),
	Fresh:   key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "token novo")),
	Inspect: key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "inspecionar")),
	Add:     key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "adicionar")),
	Edit:    key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "editar")),
	Clone:   key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "clonar")),
	Delete:  key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "remover")),
	Back:    key.NewBinding(key.WithKeys("esc", "q"), key.WithHelp("esc", "voltar")),
	Tab:     key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab", "resumo/payload")),
}

type item struct{ c store.Client }

func (i item) Title() string { return i.c.Name }
func (i item) Description() string {
	host := i.c.BaseURL
	if u, err := url.Parse(i.c.BaseURL); err == nil && u.Host != "" {
		host = u.Host
	}
	desc := fmt.Sprintf("%s · realm %s · %s", i.c.ClientID, i.c.Realm, host)
	if i.c.Env != "" {
		desc = "[" + i.c.Env + "] " + desc
	}
	return desc
}
func (i item) FilterValue() string {
	return strings.Join([]string{i.c.Name, i.c.Env, i.c.ClientID, i.c.Realm}, " ")
}

type formData struct {
	name, env, baseURL, realm, clientID, scope, secret string
}

// pendingSave is a filled form waiting for confirmation before it is written.
type pendingSave struct {
	client     store.Client
	secret     string
	secretNote string // what happens to the secret, for the dialog
}

type tokenMsg struct {
	name     string
	token    app.Token
	err      error
	clipErr  error
	clearErr error
}

// clockMsg refreshes the countdown of the inspect screen.
type clockMsg struct{}

func clockTick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return clockMsg{} })
}

type inspectMsg struct {
	client store.Client
	token  app.Token
	err    error
}

// Options configures the model. Zero values use the real clipboard.
type Options struct {
	// ClearAfter is how long the token stays in the clipboard (0 keeps it).
	ClearAfter    time.Duration
	Copy          func(string) error
	ScheduleClear func(string, time.Duration) error
}

// Model is the root Bubble Tea model.
type Model struct {
	store *store.Store
	opts  Options

	list     list.Model
	spinner  spinner.Model
	viewport viewport.Model

	screen   screen
	form     *huh.Form
	formData *formData
	formMode formMode
	target   *store.Client // client being edited, cloned or deleted
	pending  *pendingSave
	insp     *inspection

	busy          bool
	status        string
	statusErr     bool
	width, height int
}

// New builds the model from the store.
func New(s *store.Store, opts Options) Model {
	if opts.Copy == nil {
		opts.Copy = clip.Copy
	}
	if opts.ScheduleClear == nil {
		opts.ScheduleClear = clip.ScheduleClear
	}

	l := list.New(nil, list.NewDefaultDelegate(), 0, 0)
	l.Title = "Keycloak clients"
	l.SetShowStatusBar(false)
	l.AdditionalShortHelpKeys = func() []key.Binding {
		return []key.Binding{keys.Token, keys.Inspect, keys.Add}
	}
	l.AdditionalFullHelpKeys = func() []key.Binding {
		return []key.Binding{keys.Token, keys.Fresh, keys.Inspect, keys.Add, keys.Edit, keys.Clone, keys.Delete}
	}

	m := Model{
		store: s, opts: opts, list: l,
		spinner:  spinner.New(spinner.WithSpinner(spinner.Dot)),
		viewport: viewport.New(),
	}
	m.refresh("")
	if len(s.List()) == 0 {
		m.setStatus("Nenhum client salvo. Pressione a para adicionar.", false)
	}
	return m
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.list.SetSize(msg.Width, msg.Height-2)
		m.layoutInspect()
		if m.form != nil {
			m.form = m.form.WithWidth(formWidth(msg.Width))
		}
	case spinner.TickMsg:
		if !m.busy {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case tokenMsg:
		return m.handleToken(msg)
	case inspectMsg:
		return m.handleInspect(msg)
	case clockMsg:
		if m.screen != screenInspect {
			return m, nil
		}
		return m, clockTick() // View reads time.Now()
	}

	switch m.screen {
	case screenForm:
		return m.updateForm(msg)
	case screenConfirmDelete:
		return m.updateConfirm(msg)
	case screenConfirmSave:
		return m.updateConfirmSave(msg)
	case screenInspect:
		return m.updateInspect(msg)
	default:
		return m.updateList(msg)
	}
}

func (m Model) updateList(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && m.list.FilterState() != list.Filtering {
		sel, hasSel := m.selected()
		switch {
		case key.Matches(k, keys.Token, keys.Fresh, keys.Inspect) && hasSel:
			if m.busy {
				return m, nil
			}
			m.busy = true
			m.setStatus("Obtendo token de "+sel.Name+"…", false)
			if key.Matches(k, keys.Inspect) {
				return m, tea.Batch(m.spinner.Tick, m.inspectToken(sel))
			}
			return m, tea.Batch(m.spinner.Tick, m.copyToken(sel, key.Matches(k, keys.Fresh)))
		case key.Matches(k, keys.Add):
			m.setStatus("", false)
			return m.openForm(formNew, nil, nil)
		case key.Matches(k, keys.Edit) && hasSel:
			m.setStatus("", false)
			return m.openForm(formEdit, &sel, nil)
		case key.Matches(k, keys.Clone) && hasSel:
			m.setStatus("", false)
			return m.openForm(formClone, &sel, nil)
		case key.Matches(k, keys.Delete) && hasSel:
			m.target, m.screen = &sel, screenConfirmDelete
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) copyToken(c store.Client, fresh bool) tea.Cmd {
	s, opts := m.store, m.opts
	return func() tea.Msg {
		tok, err := app.GetToken(context.Background(), s, c, fresh)
		if err != nil {
			return tokenMsg{name: c.Name, err: err}
		}
		if err := opts.Copy(tok.AccessToken); err != nil {
			return tokenMsg{name: c.Name, token: tok, clipErr: err}
		}
		return tokenMsg{name: c.Name, token: tok, clearErr: opts.ScheduleClear(tok.AccessToken, opts.ClearAfter)}
	}
}

func (m Model) handleToken(msg tokenMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		m.setStatus(msg.name+": "+msg.err.Error(), true)
		return m, nil
	}
	info := " (" + msg.token.Describe() + ")"
	if msg.clipErr != nil {
		// No native clipboard (e.g. over SSH): fall back to OSC52, which we
		// cannot read back, so it is not cleared automatically.
		m.setStatus("Token de "+msg.name+" enviado via OSC52, sem limpeza automática"+info, false)
		return m, tea.SetClipboard(msg.token.AccessToken)
	}
	if msg.clearErr != nil {
		m.setStatus("Token de "+msg.name+" copiado, mas a limpeza automática falhou: "+msg.clearErr.Error(), true)
		return m, nil
	}
	clearing := ""
	if m.opts.ClearAfter > 0 {
		clearing = fmt.Sprintf(" · limpo em %s", m.opts.ClearAfter)
	}
	m.setStatus("Token de "+msg.name+" copiado"+info+clearing, false)
	return m, nil
}

func (m Model) inspectToken(c store.Client) tea.Cmd {
	s := m.store
	return func() tea.Msg {
		tok, err := app.GetToken(context.Background(), s, c, false)
		return inspectMsg{client: c, token: tok, err: err}
	}
}

func (m Model) handleInspect(msg inspectMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		m.setStatus(msg.client.Name+": "+msg.err.Error(), true)
		return m, nil
	}
	claims, err := jwt.Claims(msg.token.AccessToken)
	if err != nil {
		m.setStatus(msg.client.Name+": "+err.Error(), true)
		return m, nil
	}
	m.insp = &inspection{client: msg.client, token: msg.token, info: jwt.Parse(claims), payload: jwt.Pretty(claims)}
	m.setStatus("", false)
	m.screen = screenInspect
	m.layoutInspect()
	m.viewport.GotoTop()
	return m, clockTick()
}

// layoutInspect sizes the viewport below the header and renders the tab.
func (m *Model) layoutInspect() {
	if m.insp == nil {
		return
	}
	w := max(m.width-4, 20)
	headerHeight := lipgloss.Height(m.insp.header(w, time.Now()))
	m.viewport.SetWidth(w)
	m.viewport.SetHeight(max(m.height-headerHeight-4, 3))
	m.viewport.SetContent(m.insp.body(w))
}

func (m Model) updateInspect(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(k, keys.Back):
			m.screen, m.insp = screenList, nil
			m.setStatus("", false)
			return m, nil
		case key.Matches(k, keys.Tab):
			m.insp.tab = 1 - m.insp.tab
			m.layoutInspect()
			m.viewport.GotoTop()
			return m, nil
		case key.Matches(k, keys.Token):
			if m.busy {
				return m, nil
			}
			m.busy = true
			m.setStatus("Copiando…", false)
			return m, tea.Batch(m.spinner.Tick, m.copyToken(m.insp.client, false))
		}
	}
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// openForm shows the client form, filled from d if given (back from the
// confirmation), else from c.
func (m Model) openForm(mode formMode, c *store.Client, d *formData) (tea.Model, tea.Cmd) {
	title, secretDesc := "Novo client", ""
	if d == nil {
		d = &formData{}
		if c != nil {
			d.name, d.env, d.baseURL, d.realm, d.clientID, d.scope = c.Name, c.Env, c.BaseURL, c.Realm, c.ClientID, c.Scope
		}
	}
	switch mode {
	case formEdit:
		title, secretDesc = "Editar "+c.Name, "Deixe vazio para manter o secret atual"
	case formClone:
		title, secretDesc = "Clonar "+c.Name, "Deixe vazio para usar o secret de "+c.Name
	}

	required := func(v string) error {
		if strings.TrimSpace(v) == "" {
			return errors.New("obrigatório")
		}
		return nil
	}
	secretValidate := required
	if mode != formNew {
		secretValidate = func(string) error { return nil }
	}

	km := huh.NewDefaultKeyMap()
	km.Quit = key.NewBinding(key.WithKeys("esc", "ctrl+c"), key.WithHelp("esc", "cancelar"))

	m.form = huh.NewForm(huh.NewGroup(
		huh.NewInput().Title("Nome").Placeholder("core").Value(&d.name).Validate(required),
		huh.NewInput().Title("Ambiente").Description("Opcional: prd, hml, local…").
			Suggestions(m.envs()).Value(&d.env),
		huh.NewInput().Title("URL do Keycloak").Placeholder("https://auth.example.com").
			Description("Para Keycloak < 17, inclua /auth").Value(&d.baseURL).Validate(keycloak.ValidateBaseURL),
		huh.NewInput().Title("Realm").Value(&d.realm).Validate(required),
		huh.NewInput().Title("Client ID").Value(&d.clientID).Validate(required),
		huh.NewInput().Title("Scope").Description("Opcional, separado por espaço").Value(&d.scope),
		huh.NewInput().Title("Client secret").Description(secretDesc).
			EchoMode(huh.EchoModePassword).Value(&d.secret).Validate(secretValidate),
	).Title(title)).
		WithTheme(huh.ThemeFunc(huh.ThemeCharm)).
		WithKeyMap(km).
		WithWidth(formWidth(m.width)).
		WithShowHelp(true)

	m.formData, m.formMode, m.target, m.screen = d, mode, c, screenForm
	return m, m.form.Init()
}

func (m Model) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	f, cmd := m.form.Update(msg)
	if ff, ok := f.(*huh.Form); ok {
		m.form = ff
	}

	switch m.form.State {
	case huh.StateAborted:
		m.closeForm()
		m.setStatus("Edição cancelada.", false)
		return m, nil
	case huh.StateCompleted:
		return m.reviewForm()
	}
	return m, cmd
}

// reviewForm checks the filled form and asks for confirmation before any
// write. An edit that changes nothing writes nothing.
func (m Model) reviewForm() (tea.Model, tea.Cmd) {
	c, secret, note, err := m.formClient()
	if err == nil {
		err = m.store.Check(c)
	}
	if err != nil {
		return m.reopenForm(err.Error(), true)
	}
	if m.formMode == formEdit && secret == "" && c == *m.target {
		m.closeForm()
		m.setStatus("Nada alterado.", false)
		return m, nil
	}
	m.pending = &pendingSave{client: c, secret: secret, secretNote: note}
	m.form, m.screen = nil, screenConfirmSave
	m.setStatus("", false)
	return m, nil
}

// reopenForm goes back to the form with what was typed.
func (m Model) reopenForm(status string, isErr bool) (tea.Model, tea.Cmd) {
	m.clearPending()
	m.setStatus(status, isErr)
	return m.openForm(m.formMode, m.target, m.formData)
}

// formClient builds the client to save from the form, with its secret and a
// note on what happens to the secret.
func (m Model) formClient() (store.Client, string, string, error) {
	d := m.formData
	c := store.Client{
		Name:     strings.TrimSpace(d.name),
		Env:      strings.TrimSpace(d.env),
		BaseURL:  strings.TrimRight(strings.TrimSpace(d.baseURL), "/"),
		Realm:    strings.TrimSpace(d.realm),
		ClientID: strings.TrimSpace(d.clientID),
		Scope:    strings.TrimSpace(d.scope),
	}
	secret := strings.TrimSpace(d.secret)
	note := "novo"
	switch m.formMode {
	case formEdit:
		c.ID = m.target.ID
		if secret == "" {
			note = "mantido"
		} else {
			note = "substituído"
		}
	case formClone:
		if secret == "" {
			var err error
			if secret, err = m.store.Secret(m.target.ID); err != nil {
				return store.Client{}, "", "", fmt.Errorf("ler secret de %s: %w", m.target.Name, err)
			}
			note = "copiado de " + m.target.Name
		}
	}
	return c, secret, note, nil
}

func (m Model) updateConfirmSave(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "y", "s":
		saved, err := m.store.Save(m.pending.client, m.pending.secret)
		if err != nil {
			return m.reopenForm("Erro ao salvar: "+err.Error(), true)
		}
		m.closeForm()
		m.refresh(saved.ID)
		m.setStatus("Client "+saved.Name+" salvo.", false)
	case "n", "esc", "q":
		return m.reopenForm("", false)
	case "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// saveDialog lists what will be written; on edit and clone, the fields that
// differ from the original show old → new.
func (m Model) saveDialog() string {
	c := m.pending.client
	var orig store.Client
	if m.target != nil {
		orig = *m.target
	}
	var title string
	switch m.formMode {
	case formNew:
		title = fmt.Sprintf("Adicionar o client %q?", c.Name)
	case formEdit:
		title = fmt.Sprintf("Salvar as alterações em %q?", orig.Name)
	case formClone:
		title = fmt.Sprintf("Adicionar %q, clone de %q?", c.Name, orig.Name)
	}

	show := func(v string) string { return cmp.Or(v, "-") }
	var b strings.Builder
	b.WriteString(title + "\n")
	for _, f := range []struct{ label, old, new string }{
		{"Nome", orig.Name, c.Name},
		{"Ambiente", orig.Env, c.Env},
		{"URL", orig.BaseURL, c.BaseURL},
		{"Realm", orig.Realm, c.Realm},
		{"Client ID", orig.ClientID, c.ClientID},
		{"Scope", orig.Scope, c.Scope},
	} {
		value := show(f.new)
		if m.target != nil && f.old != f.new {
			value = changedStyle.Render(show(f.old) + " → " + show(f.new))
		}
		fmt.Fprintf(&b, "\n%s %s", labelStyle.Render(fmt.Sprintf("%-10s", f.label)), value)
	}
	secret := m.pending.secretNote
	if secret == "substituído" || secret == "novo" && m.formMode == formClone {
		secret = changedStyle.Render(secret)
	}
	fmt.Fprintf(&b, "\n%s %s", labelStyle.Render(fmt.Sprintf("%-10s", "Secret")), secret)
	b.WriteString("\n\n" + mutedStyle.Render("y/s confirma · n/esc volta ao formulário"))
	return saveDialogStyle.Render(b.String())
}

func (m *Model) clearPending() {
	if m.pending != nil {
		m.pending.secret = ""
	}
	m.pending = nil
}

func (m *Model) closeForm() {
	m.clearPending()
	if m.formData != nil {
		m.formData.secret = ""
	}
	m.form, m.formData, m.target, m.screen = nil, nil, nil, screenList
}

func (m Model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	c := m.target
	switch k.String() {
	case "y", "s":
		m.target, m.screen = nil, screenList
		if err := m.store.Delete(c.ID); err != nil {
			m.setStatus("Erro ao remover: "+err.Error(), true)
			return m, nil
		}
		m.refresh("")
		m.setStatus("Client "+c.Name+" removido.", false)
	case "n", "esc", "q":
		m.target, m.screen = nil, screenList
	case "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) View() tea.View {
	var content string
	switch m.screen {
	case screenForm:
		content = lipgloss.NewStyle().Padding(1, 2).Render(m.form.View()) + "\n" + m.statusLine()
	case screenConfirmSave:
		content = m.saveDialog()
	case screenConfirmDelete:
		content = dialogStyle.Render(fmt.Sprintf(
			"Remover %q e o secret dele do keyring?\n\n%s",
			m.target.Name, mutedStyle.Render("y/s confirma · n/esc cancela")))
	case screenInspect:
		footer := mutedStyle.Render("tab resumo/payload · ↑/↓ rolar · enter copiar token · esc voltar")
		if m.viewport.TotalLineCount() > m.viewport.Height() {
			footer += mutedStyle.Render(fmt.Sprintf(" · %.0f%%", m.viewport.ScrollPercent()*100))
		}
		if m.status != "" {
			footer = m.statusLine()
		}
		header := m.insp.header(max(m.width-4, 20), time.Now())
		content = lipgloss.NewStyle().Padding(1, 2, 0).Render(header + "\n\n" + m.viewport.View() + "\n\n" + footer)
	default:
		content = m.list.View() + "\n" + m.statusLine()
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "kctoken"
	return v
}

func (m Model) statusLine() string {
	switch {
	case m.busy:
		return statusStyle.Render(m.spinner.View() + " " + m.status)
	case m.statusErr:
		return statusStyle.Render(errStyle.Render("✗ " + m.status))
	case m.status != "":
		return statusStyle.Render(okStyle.Render(m.status))
	}
	return ""
}

func (m *Model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
}

func (m Model) selected() (store.Client, bool) {
	it, ok := m.list.SelectedItem().(item)
	return it.c, ok
}

func (m Model) envs() []string {
	var envs []string
	for _, c := range m.store.List() {
		if c.Env != "" && !slices.Contains(envs, c.Env) {
			envs = append(envs, c.Env)
		}
	}
	return envs
}

// refresh reloads the list and selects the client with selectID, if any.
func (m *Model) refresh(selectID string) {
	clients := m.store.List()
	items := make([]list.Item, len(clients))
	sel := -1
	for i, c := range clients {
		items[i] = item{c}
		if c.ID == selectID {
			sel = i
		}
	}
	m.list.ResetFilter()
	m.list.SetItems(items)
	if sel >= 0 {
		m.list.Select(sel)
	}
}

func formWidth(w int) int {
	if w <= 0 || w > 80 {
		return 80
	}
	return w - 4
}
