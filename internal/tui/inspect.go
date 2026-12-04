package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/lipgloss/v2"

	"github.com/josuedeavila/kctoken/internal/app"
	"github.com/josuedeavila/kctoken/internal/jwt"
	"github.com/josuedeavila/kctoken/internal/store"
)

const (
	tabSummary = iota
	tabPayload
)

// inspection is what the inspect screen shows; it is re-rendered on resize.
type inspection struct {
	client  store.Client
	token   app.Token
	info    jwt.Info
	payload string // indented JSON
	tab     int
}

var (
	purple = lipgloss.Color("#7D56F4")
	green  = lipgloss.Color("#04B575")
	yellow = lipgloss.Color("#F5C542")
	red    = lipgloss.Color("#FF5F87")
	gray   = lipgloss.Color("#6C6C6C")
	dim    = lipgloss.Color("#3A3A3A")

	sectionStyle  = lipgloss.NewStyle().Foreground(purple).Bold(true)
	kvLabelStyle  = lipgloss.NewStyle().Foreground(gray)
	chipStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#E4E4E4")).Background(lipgloss.Color("#3B3363")).Padding(0, 1)
	chipDimStyle  = lipgloss.NewStyle().Foreground(gray).Background(lipgloss.Color("#262626")).Padding(0, 1)
	envBadgeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#1A1A1A")).Background(yellow).Padding(0, 1).Bold(true)
	pathStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#D0D0D0"))
	tabOnStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFDF5")).Background(purple).Padding(0, 2).Bold(true)
	tabOffStyle   = lipgloss.NewStyle().Foreground(gray).Padding(0, 2)

	methodColors = map[string]string{"get": "#04B575", "post": "#5FAFFF", "put": "#F5C542", "patch": "#F5C542", "delete": "#FF5F87"}

	jsonKeyStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#AF87FF"))
	jsonStrStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#87D787"))
	jsonNumStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#F5C542"))
	jsonLitStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF87AF"))
	jsonLineRegex = regexp.MustCompile(`^(\s*)(?:"((?:[^"\\]|\\.)*)": )?(.*?)(,?)$`)
)

// inspectHeader is the fixed part above the viewport.
func (in *inspection) header(width int, now time.Time) string {
	title := titleStyle.Render(in.client.Name)
	if in.client.Env != "" {
		title += " " + envBadgeStyle.Render(in.client.Env)
	}
	title += "  " + mutedStyle.Render(in.client.ClientID+" · realm "+in.client.Realm)

	origin := "token novo"
	if in.token.Cached {
		origin = "do cache"
	}
	exp, iat := in.info.ExpiresAt, in.info.IssuedAt
	var state, bar string
	switch {
	case exp.IsZero():
		state = mutedStyle.Render("● sem data de expiração · " + origin)
	default:
		left := exp.Sub(now)
		color, label := green, "válido"
		switch {
		case left <= 0:
			color, label = red, "expirado"
		case left < 5*time.Minute:
			color, label = yellow, "expira logo"
		}
		dot := lipgloss.NewStyle().Foreground(color).Render("●")
		when := fmt.Sprintf("expira em %s (%s)", max(left, 0).Round(time.Second), exp.Format("15:04:05"))
		state = dot + " " + lipgloss.NewStyle().Foreground(color).Bold(true).Render(label) + mutedStyle.Render(" · "+when+" · "+origin)
		if !iat.IsZero() && exp.After(iat) {
			ratio := min(max(float64(left)/float64(exp.Sub(iat)), 0), 1)
			bar = validityBar(ratio, min(46, width-8), color)
		}
	}

	tabs := []string{"Resumo", "Payload"}
	for i, t := range tabs {
		if i == in.tab {
			tabs[i] = tabOnStyle.Render(t)
		} else {
			tabs[i] = tabOffStyle.Render(t)
		}
	}

	lines := []string{title, "", state}
	if bar != "" {
		lines = append(lines, bar)
	}
	lines = append(lines, "", lipgloss.JoinHorizontal(lipgloss.Top, tabs...))
	return strings.Join(lines, "\n")
}

// validityBar shows how much of the token lifetime is left.
func validityBar(ratio float64, width int, c color.Color) string {
	if width < 10 {
		return ""
	}
	bar := progress.New(progress.WithColors(c), progress.WithWidth(width),
		progress.WithFillCharacters(progress.DefaultFullCharFullBlock, progress.DefaultEmptyCharBlock))
	bar.EmptyColor = dim
	return bar.ViewAs(ratio)
}

// body renders the active tab for the viewport.
func (in *inspection) body(width int) string {
	if in.tab == tabPayload {
		return lipgloss.NewStyle().Width(width).Render(highlightJSON(in.payload))
	}
	return in.summary(width)
}

func (in *inspection) summary(width int) string {
	info := in.info
	var b strings.Builder
	section := func(title string, count int) {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		h := sectionStyle.Render(strings.ToUpper(title))
		if count > 0 {
			h += mutedStyle.Render(fmt.Sprintf("  %d", count))
		}
		b.WriteString(h + "\n")
	}

	section("Identidade", 0)
	rows := [][2]string{
		{"Client", info.Client},
		{"Usuário", info.Username},
		{"Subject", info.Subject},
		{"Issuer", info.Issuer},
		{"Audience", strings.Join(info.Audience, ", ")},
	}
	if !info.IssuedAt.IsZero() {
		rows = append(rows, [2]string{"Emitido", info.IssuedAt.Format("02/01/2006 15:04:05")})
	}
	for _, r := range rows {
		if r[1] != "" {
			b.WriteString(keyValue(r[0], r[1], width) + "\n")
		}
	}

	if len(info.Scopes) > 0 {
		section("Scopes", len(info.Scopes))
		b.WriteString(chips(info.Scopes, width, func(string) bool { return false }) + "\n")
	}

	if len(info.RealmRoles) > 0 {
		section("Roles do realm", len(info.RealmRoles))
		b.WriteString(chips(info.RealmRoles, width, jwt.IsDefault) + "\n")
	}

	if len(info.ClientRoles) > 0 {
		section("Roles por client", 0)
		for i, cr := range info.ClientRoles {
			if i > 0 {
				b.WriteString("\n")
			}
			name := lipgloss.NewStyle().Bold(true).Render("▸ " + cr.Client)
			b.WriteString("  " + name + mutedStyle.Render(fmt.Sprintf("  %d", len(cr.Roles))) + "\n")
			if routes, ok := jwt.Routes(cr.Roles); ok {
				b.WriteString(routeTable(routes, width-4) + "\n")
				continue
			}
			isDim := func(string) bool { return cr.Client == "account" }
			b.WriteString(indent(chips(cr.Roles, width-4, isDim), 2) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// keyValue renders "  Label     value", wrapping the value under itself.
func keyValue(label, value string, width int) string {
	const labelWidth = 12
	l := kvLabelStyle.Width(labelWidth).Render(label)
	v := lipgloss.NewStyle().Width(max(width-labelWidth-2, 10)).Render(value)
	return "  " + lipgloss.JoinHorizontal(lipgloss.Top, l, v)
}

// chips lays out items as tags, wrapping to the next line when full.
func chips(items []string, width int, isDim func(string) bool) string {
	const gap = 1
	var lines []string
	var line []string
	lineWidth := 0
	for _, it := range items {
		style := chipStyle
		if isDim(it) {
			style = chipDimStyle
		}
		chip := style.Render(it)
		w := lipgloss.Width(chip)
		if lineWidth > 0 && lineWidth+gap+w > width-2 {
			lines = append(lines, strings.Join(line, strings.Repeat(" ", gap)))
			line, lineWidth = nil, 0
		}
		if lineWidth > 0 {
			lineWidth += gap
		}
		line = append(line, chip)
		lineWidth += w
	}
	if len(line) > 0 {
		lines = append(lines, strings.Join(line, strings.Repeat(" ", gap)))
	}
	return indent(strings.Join(lines, "\n"), 2)
}

// routeTable renders route roles as a path × method matrix:
//
//	ROTA                       GET    PATCH
//	/orders/[order_id]/        GET    PATCH
//	/orders/                   GET      ·
func routeTable(routes []jwt.Route, width int) string {
	var methods []string
	for _, r := range routes {
		for _, m := range r.Methods {
			if !slices.Contains(methods, m) {
				methods = append(methods, m)
			}
		}
	}
	slices.SortFunc(methods, func(a, b string) int { return jwt.MethodOrder(a) - jwt.MethodOrder(b) })

	cell := 8
	if width < 80 {
		cell = 6 // fits "DELETE"
	}
	pathWidth := 0
	for _, r := range routes {
		pathWidth = max(pathWidth, lipgloss.Width(r.Path))
	}
	pathWidth = max(min(pathWidth, width-len(methods)*(cell+1)-4), 12)

	head := []string{kvLabelStyle.Width(pathWidth).Render("ROTA")}
	for _, m := range methods {
		head = append(head, " ", kvLabelStyle.Width(cell).Align(lipgloss.Center).Render(strings.ToUpper(m)))
	}
	lines := []string{lipgloss.JoinHorizontal(lipgloss.Top, head...)}

	for _, r := range routes {
		row := []string{pathStyle.Width(pathWidth).Render(wrapPath(r.Path, pathWidth))}
		for _, m := range methods {
			c := lipgloss.NewStyle().Foreground(dim).Width(cell).Align(lipgloss.Center).Render("·")
			if slices.Contains(r.Methods, m) {
				c = methodBadge(m, cell)
			}
			row = append(row, " ", c)
		}
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, row...))
	}
	return indent(strings.Join(lines, "\n"), 4)
}

// wrapPath breaks a route after "/" so each line fits width; continuation
// lines are indented by two spaces.
func wrapPath(path string, width int) string {
	var lines []string
	var line string
	for _, seg := range strings.SplitAfter(path, "/") {
		if seg == "" {
			continue
		}
		limit := width
		if len(lines) > 0 {
			limit = width - 2
		}
		if line != "" && lipgloss.Width(line+seg) > limit {
			lines = append(lines, line)
			line = ""
		}
		line += seg
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n  ")
}

func methodBadge(m string, width int) string {
	color, ok := methodColors[m]
	if !ok {
		color = "#8A8A8A"
	}
	// Colored text, not a background: backgrounds merge across rows.
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).
		Bold(true).Width(width).Align(lipgloss.Center).Render(strings.ToUpper(m))
}

// highlightJSON colors keys and values of indented JSON, line by line.
func highlightJSON(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		m := jsonLineRegex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ws, k, v, comma := m[1], m[2], m[3], m[4]
		out := ws
		if k != "" {
			out += jsonKeyStyle.Render(`"`+k+`"`) + ": "
		}
		switch {
		case strings.HasPrefix(v, `"`):
			out += jsonStrStyle.Render(v)
		case v == "true" || v == "false" || v == "null":
			out += jsonLitStyle.Render(v)
		case v != "" && strings.ContainsAny(v[:1], "-0123456789"):
			out += jsonNumStyle.Render(v)
		default:
			out += mutedStyle.Render(v) // brackets
		}
		lines[i] = out + mutedStyle.Render(comma)
	}
	return strings.Join(lines, "\n")
}

func indent(s string, n int) string {
	pad := strings.Repeat(" ", n)
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}
