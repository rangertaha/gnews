// SPDX-License-Identifier: MIT

// Package tui is a terminal reader for saved articles: newspaper tui.
package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

// pageSize is how many articles the list loads at a time.
const pageSize = 200

type screen int

const (
	screenList screen = iota
	screenReader
	screenSites
)

type promptKind int

const (
	promptNone   promptKind = iota
	promptFilter            // "/": search words and site:, lang:, since:
	promptFetch             // "a": add an article by URL
	promptGNews             // "N": Google News search
)

// Model is the reader's state. Create it with New.
type Model struct {
	b      Backend
	ctx    context.Context
	width  int
	height int
	screen screen
	help   bool

	// Article list.
	filter  Filter
	items   []service.ArticleSummary
	total   int64
	cursor  int
	top     int
	loading bool

	// Sites.
	sites      []store.SiteSummary
	siteCursor int
	siteTop    int

	// Reader.
	art     *store.Article
	vp      viewport.Model
	panel   bool // keywords, summary and entities beside the text
	summary bool // summary mode: summaries only, for skimming

	prompt promptKind
	input  textinput.Model

	status    string
	statusErr bool
	busy      string // what is running, e.g. "Fetching …"
	confirm   uint   // article ID waiting for a second "d"

	// OpenURL opens a link in the browser; replaceable for tests.
	OpenURL func(string) error
}

// New returns a reader on b. ctx bounds the backend calls.
func New(ctx context.Context, b Backend) *Model {
	in := textinput.New()
	in.SetVirtualCursor(true)
	st := in.Styles()
	st.Cursor.Blink = false // a steady cursor: no timer running while typing
	in.SetStyles(st)
	return &Model{
		b: b, ctx: ctx, width: 80, height: 24, panel: true,
		filter: Filter{Limit: pageSize}, vp: viewport.New(), input: in,
		OpenURL: openBrowser,
	}
}

// Run starts the reader on the terminal and returns when the user quits.
func Run(ctx context.Context, b Backend, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := tea.NewProgram(New(ctx, b), tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out))
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// Messages from commands.
type (
	listMsg struct {
		items  []service.ArticleSummary
		total  int64
		offset int
		err    error
	}
	sitesMsg struct {
		sites []store.SiteSummary
		err   error
	}
	articleMsg struct {
		art *store.Article
		err error
	}
	flagsMsg struct {
		id            uint
		read, starred *bool
		err           error
	}
	deletedMsg struct {
		id  uint
		err error
	}
	fetchedMsg struct {
		art *store.Article
		err error
	}
	collectedMsg struct {
		what string
		run  *store.JobRun
		err  error
	}
	statusMsg struct {
		text string
		err  bool
	}
)

func (m *Model) Init() tea.Cmd { return tea.Batch(m.loadList(0), m.loadSites()) }

func (m *Model) loadList(offset int) tea.Cmd {
	m.loading = true
	f := m.filter
	f.Offset, f.Limit = offset, pageSize
	return func() tea.Msg {
		items, total, err := m.b.List(m.ctx, f)
		return listMsg{items, total, offset, err}
	}
}

func (m *Model) loadSites() tea.Cmd {
	return func() tea.Msg {
		s, err := m.b.Sites(m.ctx)
		return sitesMsg{s, err}
	}
}

func (m *Model) openArticle(id uint) tea.Cmd {
	return func() tea.Msg {
		a, err := m.b.Get(m.ctx, id)
		return articleMsg{a, err}
	}
}

func (m *Model) setFlags(id uint, read, starred *bool) tea.Cmd {
	return func() tea.Msg {
		return flagsMsg{id, read, starred, m.b.SetFlags(m.ctx, id, read, starred)}
	}
}

func (m *Model) collect(what string, req service.CollectRequest) tea.Cmd {
	m.busy = what + " …"
	return func() tea.Msg {
		run, err := m.b.Collect(m.ctx, req)
		return collectedMsg{what, run, err}
	}
}

func (m *Model) setStatus(text string, isErr bool) {
	m.status, m.statusErr = text, isErr
}

// Update handles a message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layoutReader()
		return m, nil

	case listMsg:
		m.loading = false
		if msg.err != nil {
			m.setStatus("Loading articles: "+msg.err.Error(), true)
			return m, nil
		}
		if msg.offset == 0 {
			m.items = msg.items
		} else {
			m.items = append(m.items, msg.items...)
		}
		m.total = msg.total
		m.cursor = min(m.cursor, max(len(m.items)-1, 0))
		m.scrollList()
		return m, nil

	case sitesMsg:
		if msg.err != nil {
			m.setStatus("Loading sites: "+msg.err.Error(), true)
			return m, nil
		}
		m.sites = msg.sites
		m.siteCursor = min(m.siteCursor, max(len(m.sites)-1, 0))
		return m, nil

	case articleMsg:
		if msg.err != nil {
			m.setStatus("Opening article: "+msg.err.Error(), true)
			return m, nil
		}
		m.art = msg.art
		m.screen = screenReader
		m.layoutReader()
		m.vp.GotoTop()
		if !m.art.Read {
			t := true
			return m, m.setFlags(m.art.ID, &t, nil)
		}
		return m, nil

	case flagsMsg:
		if msg.err != nil {
			m.setStatus("Saving: "+msg.err.Error(), true)
			return m, nil
		}
		for i := range m.items {
			if m.items[i].ID == msg.id {
				if msg.read != nil {
					m.items[i].Read = *msg.read
				}
				if msg.starred != nil {
					m.items[i].Starred = *msg.starred
				}
			}
		}
		if m.art != nil && m.art.ID == msg.id {
			if msg.read != nil {
				m.art.Read = *msg.read
			}
			if msg.starred != nil {
				m.art.Starred = *msg.starred
			}
		}
		return m, nil

	case deletedMsg:
		if msg.err != nil {
			m.setStatus("Deleting: "+msg.err.Error(), true)
			return m, nil
		}
		for i := range m.items {
			if m.items[i].ID == msg.id {
				m.items = append(m.items[:i], m.items[i+1:]...)
				m.total--
				break
			}
		}
		m.cursor = min(m.cursor, max(len(m.items)-1, 0))
		if m.screen == screenReader && m.art != nil && m.art.ID == msg.id {
			m.screen, m.art = screenList, nil
		}
		m.setStatus("Deleted", false)
		return m, m.loadSites()

	case fetchedMsg:
		m.busy = ""
		if msg.err != nil {
			m.setStatus("Fetching: "+msg.err.Error(), true)
			return m, nil
		}
		m.setStatus("Saved "+msg.art.Title, false)
		return m, tea.Batch(m.loadList(0), m.loadSites(), func() tea.Msg { return articleMsg{msg.art, nil} })

	case collectedMsg:
		m.busy = ""
		if msg.err != nil {
			m.setStatus(msg.what+": "+msg.err.Error(), true)
		} else {
			m.setStatus(fmt.Sprintf("%s: %d found, %d new, %d saved, %d failed",
				msg.what, msg.run.Found, msg.run.New, msg.run.Saved, msg.run.Failed), msg.run.Failed > 0 && msg.run.Saved == 0)
		}
		return m, tea.Batch(m.loadList(0), m.loadSites())

	case statusMsg:
		m.setStatus(msg.text, msg.err)
		return m, nil

	case tea.MouseWheelMsg:
		return m, m.wheel(msg.Mouse())

	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	if m.prompt != promptNone {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) wheel(ev tea.Mouse) tea.Cmd {
	step := 0
	switch ev.Button {
	case tea.MouseWheelUp:
		step = -3
	case tea.MouseWheelDown:
		step = 3
	default:
		return nil
	}
	switch m.screen {
	case screenReader:
		if step < 0 {
			m.vp.ScrollUp(-step)
		} else {
			m.vp.ScrollDown(step)
		}
	case screenSites:
		m.moveSite(step)
	default:
		return m.moveList(step)
	}
	return nil
}

// key handles a key press.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.prompt != promptNone {
		return m.promptKey(msg)
	}
	if m.help {
		m.help = false // any key closes the help
		return nil
	}
	if k != "d" {
		m.confirm = 0
	}
	switch k {
	case "?":
		m.help = true
		return nil
	case "1":
		m.screen = screenList
		return nil
	case "2", "S":
		m.screen = screenSites
		return m.loadSites()
	case "a":
		return m.startPrompt(promptFetch, "URL: ", "")
	case "N":
		return m.startPrompt(promptGNews, "Google News: ", "")
	case "z":
		m.summary = !m.summary
		m.layoutReader()
		m.scrollList()
		if m.summary {
			m.setStatus("Summary mode: summaries only", false)
		} else {
			m.setStatus("Summary mode off", false)
		}
		return nil
	}
	switch m.screen {
	case screenReader:
		return m.readerKey(k)
	case screenSites:
		return m.sitesKey(k)
	}
	return m.listKey(k)
}

func (m *Model) listKey(k string) tea.Cmd {
	half := max(m.listRows()/2, 1)
	switch k {
	case "q", "esc":
		if k == "esc" && m.filterActive() {
			m.filter = Filter{Limit: pageSize}
			m.cursor, m.top = 0, 0
			m.setStatus("Filters cleared", false)
			return m.loadList(0)
		}
		if k == "q" {
			return tea.Quit
		}
	case "j", "down":
		return m.moveList(1)
	case "k", "up":
		return m.moveList(-1)
	case "ctrl+d", "pgdown", "space":
		return m.moveList(half * 2)
	case "ctrl+u", "pgup", "b":
		return m.moveList(-half * 2)
	case "g", "home":
		m.cursor = 0
		m.scrollList()
	case "G", "end":
		return m.moveList(len(m.items))
	case "enter", "l", "right":
		if a := m.current(); a != nil {
			return m.openArticle(a.ID)
		}
	case "/":
		return m.startPrompt(promptFilter, "/ ", m.filterString())
	case "u":
		m.filter.Unread = !m.filter.Unread
		m.cursor, m.top = 0, 0
		return m.loadList(0)
	case "*":
		m.filter.Starred = !m.filter.Starred
		m.cursor, m.top = 0, 0
		return m.loadList(0)
	case "r":
		m.setStatus("Reloaded", false)
		return tea.Batch(m.loadList(0), m.loadSites())
	}
	if a := m.current(); a != nil {
		return m.articleKey(k, a.ID, a.URL, a.Title, a.Site, a.Read, a.Starred)
	}
	return nil
}

func (m *Model) readerKey(k string) tea.Cmd {
	if m.art == nil {
		m.screen = screenList
		return nil
	}
	switch k {
	case "q", "esc", "h", "left", "backspace":
		m.screen = screenList
		return nil
	case "j", "down":
		m.vp.ScrollDown(1)
	case "k", "up":
		m.vp.ScrollUp(1)
	case "space", "pgdown", "ctrl+f":
		m.vp.PageDown()
	case "b", "pgup", "ctrl+b":
		m.vp.PageUp()
	case "ctrl+d":
		m.vp.HalfPageDown()
	case "ctrl+u":
		m.vp.HalfPageUp()
	case "g", "home":
		m.vp.GotoTop()
	case "G", "end":
		m.vp.GotoBottom()
	case "tab", "i":
		m.panel = !m.panel
		m.layoutReader()
	case "n", "p":
		step := 1
		if k == "p" {
			step = -1
		}
		i := m.cursor + step
		if i < 0 || i >= len(m.items) {
			return nil
		}
		m.cursor = i
		m.scrollList()
		return m.openArticle(m.items[i].ID)
	default:
		a := m.art
		return m.articleKey(k, a.ID, a.URL, a.Title, a.Site, a.Read, a.Starred)
	}
	return nil
}

// articleKey handles the keys that act on one article, in the list and the
// reader.
func (m *Model) articleKey(k string, id uint, link, title, site string, read, starred bool) tea.Cmd {
	switch k {
	case "s":
		v := !starred
		return m.setFlags(id, nil, &v)
	case "m":
		v := !read
		return m.setFlags(id, &v, nil)
	case "o":
		return func() tea.Msg {
			if err := m.OpenURL(link); err != nil {
				return statusMsg{"Opening browser: " + err.Error(), true}
			}
			return statusMsg{"Opened in the browser", false}
		}
	case "y":
		m.setStatus("Copied "+link, false)
		return tea.SetClipboard(link)
	case "d":
		if m.confirm != id {
			m.confirm = id
			m.setStatus(fmt.Sprintf("Press d again to delete %q", truncate(title, 50)), true)
			return nil
		}
		m.confirm = 0
		return func() tea.Msg { return deletedMsg{id, m.b.Delete(m.ctx, id)} }
	case "R":
		return m.collect("Refreshing "+site, service.CollectRequest{Site: "https://" + site})
	}
	return nil
}

func (m *Model) sitesKey(k string) tea.Cmd {
	switch k {
	case "q":
		return tea.Quit
	case "esc", "h", "left":
		m.screen = screenList
	case "j", "down":
		m.moveSite(1)
	case "k", "up":
		m.moveSite(-1)
	case "g", "home":
		m.moveSite(-len(m.sites))
	case "G", "end":
		m.moveSite(len(m.sites))
	case "r":
		return m.loadSites()
	case "enter", "l", "right":
		if s := m.currentSite(); s != nil {
			m.filter = Filter{Limit: pageSize, Site: s.Site}
			m.cursor, m.top, m.screen = 0, 0, screenList
			return m.loadList(0)
		}
	case "R":
		if s := m.currentSite(); s != nil {
			return m.collect("Refreshing "+s.Site, service.CollectRequest{Site: "https://" + s.Site})
		}
	}
	return nil
}

func (m *Model) startPrompt(kind promptKind, label, value string) tea.Cmd {
	m.prompt = kind
	m.input.Prompt = label
	m.input.SetValue(value)
	m.input.CursorEnd()
	m.input.SetWidth(max(m.width-len(label)-2, 10))
	return m.input.Focus()
}

func (m *Model) promptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.prompt = promptNone
		m.input.Blur()
		return nil
	case "enter":
		kind, value := m.prompt, strings.TrimSpace(m.input.Value())
		m.prompt = promptNone
		m.input.Blur()
		return m.submit(kind, value)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *Model) submit(kind promptKind, value string) tea.Cmd {
	switch kind {
	case promptFilter:
		f, err := parseFilter(value)
		if err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		f.Unread, f.Starred, f.Limit = m.filter.Unread, m.filter.Starred, pageSize
		m.filter = f
		m.cursor, m.top, m.screen = 0, 0, screenList
		return m.loadList(0)
	case promptFetch:
		if value == "" {
			return nil
		}
		m.busy = "Fetching " + value + " …"
		return func() tea.Msg {
			a, err := m.b.Fetch(m.ctx, value)
			return fetchedMsg{a, err}
		}
	case promptGNews:
		if value == "" {
			return nil
		}
		return m.collect("Google News “"+value+"”", service.CollectRequest{
			GNews: &service.GNewsQuery{Keyword: value, MaxResults: 30}, Limit: 30})
	}
	return nil
}

// parseFilter reads "site:x lang:de since:2026-12-01 words".
func parseFilter(s string) (Filter, error) {
	var f Filter
	var words []string
	for _, tok := range strings.Fields(s) {
		key, val, ok := strings.Cut(tok, ":")
		switch {
		case ok && key == "site":
			f.Site = val
		case ok && (key == "lang" || key == "language"):
			f.Language = val
		case ok && key == "since":
			t, err := time.Parse("2006-01-02", val)
			if err != nil {
				return f, fmt.Errorf("since:%s: want YYYY-MM-DD", val)
			}
			f.Since = t
		default:
			words = append(words, tok)
		}
	}
	f.Search = strings.Join(words, " ")
	return f, nil
}

func (m *Model) filterString() string {
	var parts []string
	if m.filter.Site != "" {
		parts = append(parts, "site:"+m.filter.Site)
	}
	if m.filter.Language != "" {
		parts = append(parts, "lang:"+m.filter.Language)
	}
	if !m.filter.Since.IsZero() {
		parts = append(parts, "since:"+m.filter.Since.Format("2006-01-02"))
	}
	if m.filter.Search != "" {
		parts = append(parts, m.filter.Search)
	}
	return strings.Join(parts, " ")
}

func (m *Model) filterActive() bool {
	return m.filterString() != "" || m.filter.Unread || m.filter.Starred
}

func (m *Model) current() *service.ArticleSummary {
	if m.cursor < 0 || m.cursor >= len(m.items) {
		return nil
	}
	return &m.items[m.cursor]
}

func (m *Model) currentSite() *store.SiteSummary {
	if m.siteCursor < 0 || m.siteCursor >= len(m.sites) {
		return nil
	}
	return &m.sites[m.siteCursor]
}

// moveList moves the cursor, loading the next page when it reaches the end.
func (m *Model) moveList(step int) tea.Cmd {
	m.cursor = max(0, min(m.cursor+step, len(m.items)-1))
	m.scrollList()
	if m.cursor >= len(m.items)-1 && int64(len(m.items)) < m.total && !m.loading {
		return m.loadList(len(m.items))
	}
	return nil
}

func (m *Model) moveSite(step int) {
	m.siteCursor = max(0, min(m.siteCursor+step, len(m.sites)-1))
	rows := m.bodyHeight() - 1
	if m.siteCursor < m.siteTop {
		m.siteTop = m.siteCursor
	} else if m.siteCursor >= m.siteTop+rows {
		m.siteTop = m.siteCursor - rows + 1
	}
}

// rowHeight is the lines one article takes in the list.
func (m *Model) rowHeight() int {
	if m.summary {
		return 3
	}
	return 1
}

func (m *Model) listRows() int { return max(m.bodyHeight()/m.rowHeight(), 1) }

func (m *Model) scrollList() {
	rows := m.listRows()
	if m.cursor < m.top {
		m.top = m.cursor
	} else if m.cursor >= m.top+rows {
		m.top = m.cursor - rows + 1
	}
	m.top = max(0, m.top)
}

// bodyHeight is the screen minus the header, prompt/status and key lines.
func (m *Model) bodyHeight() int { return max(m.height-3, 1) }

// Styles.
var (
	accent    = lipgloss.Color("12")
	dimColor  = lipgloss.Color("8")
	starColor = lipgloss.Color("11")
	errColor  = lipgloss.Color("9")

	tabStyle      = lipgloss.NewStyle().Padding(0, 1)
	activeTab     = tabStyle.Bold(true).Foreground(accent).Underline(true)
	dim           = lipgloss.NewStyle().Foreground(dimColor)
	bold          = lipgloss.NewStyle().Bold(true)
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(accent)
	selected      = lipgloss.NewStyle().Reverse(true)
	starStyle     = lipgloss.NewStyle().Foreground(starColor)
	unreadStyle   = lipgloss.NewStyle().Foreground(accent)
	errStyle      = lipgloss.NewStyle().Foreground(errColor)
	panelStyle    = lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderLeft(true).BorderForeground(dimColor).PaddingLeft(1)
	helpBoxStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 2)
	keyStyle      = lipgloss.NewStyle().Foreground(accent).Bold(true)
	readerMaxText = 100
)

// View renders the screen.
func (m *Model) View() tea.View {
	var body string
	switch {
	case m.help:
		body = m.helpView()
	case m.screen == screenReader && m.art != nil:
		body = m.readerView()
	case m.screen == screenSites:
		body = m.sitesView()
	default:
		body = m.listView()
	}
	body = lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body)
	v := tea.NewView(lipgloss.JoinVertical(lipgloss.Left, m.headerView(), body, m.statusView(), m.keysView()))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "newspaper"
	return v
}

func (m *Model) headerView() string {
	tab := func(s screen, label string) string {
		if m.screen == s || (s == screenList && m.screen == screenReader) {
			return activeTab.Render(label)
		}
		return tabStyle.Render(label)
	}
	left := bold.Render(" newspaper ") + tab(screenList, "1 Articles") + tab(screenSites, "2 Sites")
	right := dim.Render(truncate(m.b.Location(), max(m.width-lipgloss.Width(left)-2, 0)) + " ")
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) statusView() string {
	switch {
	case m.prompt != promptNone:
		return m.input.View()
	case m.busy != "":
		return unreadStyle.Render("⋯ " + truncate(m.busy, m.width-3))
	case m.status != "":
		if m.statusErr {
			return errStyle.Render(truncate(m.status, m.width))
		}
		return truncate(m.status, m.width)
	}
	return ""
}

func (m *Model) keysView() string {
	var keys string
	switch {
	case m.prompt == promptFilter:
		keys = "enter search · esc cancel · site:example.com lang:de since:2026-12-01 words"
	case m.prompt != promptNone:
		keys = "enter go · esc cancel"
	case m.screen == screenReader:
		keys = "j/k scroll · n/p next/prev · i panel · z summary · s star · m read · o browser · y copy · esc back · ? help"
	case m.screen == screenSites:
		keys = "enter open · R refresh site · r reload · esc back · ? help"
	default:
		keys = "enter read · / search · u unread · * starred · s star · a add URL · N Google News · 2 sites · ? help · q quit"
	}
	return dim.Render(truncate(keys, m.width))
}

func (m *Model) listView() string {
	if len(m.items) == 0 {
		switch {
		case m.loading:
			return dim.Render("  Loading …")
		case m.filterActive():
			return dim.Render("  No articles match. Press esc to clear the filters.")
		default:
			return dim.Render("  No articles yet. Press a to add one by URL, N to search Google News,\n" +
				"  or save some with newspaper serve, build --download or gnews --download.")
		}
	}
	var b strings.Builder
	title := fmt.Sprintf("%d articles", m.total)
	if m.total == 1 {
		title = "1 article"
	}
	if f := m.filterString(); f != "" {
		title += " · " + f
	}
	if m.filter.Unread {
		title += " · unread"
	}
	if m.filter.Starred {
		title += " · starred"
	}
	rows := m.listRows()
	end := min(m.top+rows, len(m.items))
	for i := m.top; i < end; i++ {
		b.WriteString(m.row(&m.items[i], i == m.cursor))
		b.WriteByte('\n')
	}
	return dim.Render(" "+truncate(title, m.width-2)) + "\n" + strings.TrimRight(b.String(), "\n")
}

func (m *Model) row(a *service.ArticleSummary, sel bool) string {
	mark := " "
	switch {
	case a.Starred:
		mark = starStyle.Render("★")
	case !a.Read:
		mark = unreadStyle.Render("●")
	}
	date := shortDate(a.PublishDate, a.SavedAt)
	site := padRight(truncate(a.Site, 18), 18)
	words := fmt.Sprintf("%5d", a.WordCount)
	titleW := max(m.width-2-1-7-19-6-2, 10)
	title := padRight(truncate(a.Title, titleW), titleW)
	line := fmt.Sprintf(" %s %s %s %s %s ", mark, dim.Render(date), dim.Render(site), title, dim.Render(words))
	if sel {
		line = fmt.Sprintf(" %s %s %s %s %s ", mark, date, site, title, words)
		line = selected.Render(line)
	}
	if !m.summary {
		return line
	}
	sum := a.Summary
	if sum == "" {
		sum = "(no summary)"
	}
	indent := strings.Repeat(" ", 3)
	wrapped := ansi.Wrap(oneLine(sum), max(m.width-6, 10), "")
	lines := strings.SplitN(wrapped, "\n", 3)
	if len(lines) > 2 {
		lines = lines[:2]
		lines[1] = truncate(lines[1]+" …", m.width-6)
	}
	for len(lines) < 2 {
		lines = append(lines, "")
	}
	return line + "\n" + dim.Render(indent+lines[0]) + "\n" + dim.Render(indent+lines[1])
}

// layoutReader sizes the viewport and renders the article into it.
func (m *Model) layoutReader() {
	if m.art == nil {
		return
	}
	textW, _ := m.readerWidths()
	m.vp.SetWidth(textW)
	m.vp.SetHeight(max(m.bodyHeight()-m.readerHeaderHeight(textW), 1))
	m.vp.SetContent(m.readerBody(textW))
}

// readerWidths splits the screen between the text and the side panel.
func (m *Model) readerWidths() (text, panel int) {
	if m.panel && m.width >= 90 {
		panel = min(max(m.width/3, 30), 44)
	}
	text = min(m.width-panel-2, readerMaxText)
	return max(text, 20), panel
}

func (m *Model) readerHeader(w int) string {
	a := m.art
	meta := []string{a.Site}
	if a.PublishDate != nil {
		meta = append(meta, a.PublishDate.Local().Format("Mon 2 Jan 2006 15:04"))
	}
	if len(a.Authors) > 0 {
		meta = append(meta, strings.Join(a.Authors, ", "))
	}
	meta = append(meta, fmt.Sprintf("%d words", a.WordCount))
	if a.Starred {
		meta = append(meta, starStyle.Render("★ starred"))
	}
	return titleStyle.Render(ansi.Wrap(a.Title, w, "")) + "\n" + dim.Render(ansi.Wrap(strings.Join(meta, " · "), w, "")) + "\n"
}

func (m *Model) readerHeaderHeight(w int) int { return lipgloss.Height(m.readerHeader(w)) + 1 }

func (m *Model) readerBody(w int) string {
	a := m.art
	if m.summary {
		if a.Summary == "" {
			return dim.Render("No summary for this article. Press z to show the text.")
		}
		return ansi.Wrap(a.Summary, w, "")
	}
	text := a.Text
	if text == "" {
		text = a.Description
	}
	if text == "" {
		return dim.Render("No text was extracted. Press o to open it in the browser.")
	}
	paras := strings.Split(text, "\n")
	out := make([]string, 0, len(paras))
	for _, p := range paras {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, ansi.Wrap(p, w, ""))
		}
	}
	return strings.Join(out, "\n\n")
}

func (m *Model) readerView() string {
	textW, panelW := m.readerWidths()
	left := m.readerHeader(textW) + "\n" + m.vp.View()
	// Width includes the padding: the text keeps its full wrap width.
	left = lipgloss.NewStyle().Width(textW + 1).PaddingLeft(1).Render(left)
	if panelW == 0 {
		return left
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", panelStyle.Width(panelW).Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(m.panelView(panelW-2)))
}

func (m *Model) panelView(w int) string {
	a := m.art
	var b strings.Builder
	section := func(name, body string) {
		if body == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(bold.Foreground(accent).Render(name) + "\n" + body + "\n")
	}
	if !m.summary {
		section("Summary", ansi.Wrap(a.Summary, w, ""))
	}
	section("Keywords", ansi.Wrap(strings.Join(a.Keywords, ", "), w, ""))
	if len(a.Entities) > 0 {
		byType := map[string][]string{}
		for _, e := range a.Entities {
			byType[e.Type] = append(byType[e.Type], e.Text)
		}
		types := make([]string, 0, len(byType))
		for t := range byType {
			types = append(types, t)
		}
		sort.Strings(types)
		var eb strings.Builder
		for _, t := range types {
			names := byType[t]
			if len(names) > 8 {
				names = names[:8]
			}
			eb.WriteString(dim.Render(strings.ToLower(t)+": ") + ansi.Wrap(strings.Join(names, ", "), w, "") + "\n")
		}
		section("Entities", strings.TrimRight(eb.String(), "\n"))
	}
	section("Link", dim.Render(ansi.Hardwrap(a.URL, w, false)))
	return b.String()
}

func (m *Model) sitesView() string {
	if len(m.sites) == 0 {
		return dim.Render("  No sites yet.")
	}
	var b strings.Builder
	b.WriteString(dim.Render(fmt.Sprintf(" %-32s %9s %8s  %s", "site", "articles", "unread", "latest")) + "\n")
	rows := m.bodyHeight() - 1
	end := min(m.siteTop+rows, len(m.sites))
	for i := m.siteTop; i < end; i++ {
		s := m.sites[i]
		latest := ""
		if !s.Latest.IsZero() {
			latest = s.Latest.Local().Format("2006-01-02 15:04")
		}
		line := fmt.Sprintf(" %-32s %9d %8d  %s ", truncate(s.Site, 32), s.Articles, s.Unread, latest)
		if i == m.siteCursor {
			line = selected.Render(padRight(line, min(m.width, 80)))
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

var helpKeys = [][2]string{
	{"", "Everywhere"},
	{"1 / 2", "articles / sites"},
	{"a", "add an article by URL"},
	{"N", "search Google News and save the results"},
	{"z", "summary mode: summaries only"},
	{"?", "this help"},
	{"ctrl+c", "quit"},
	{"", "Articles"},
	{"j k ↑ ↓", "move"},
	{"space b", "page down / up"},
	{"g G", "first / last"},
	{"enter", "read"},
	{"/", "search: words, site:, lang:, since:YYYY-MM-DD"},
	{"u *", "only unread / only starred"},
	{"esc", "clear filters"},
	{"r", "reload"},
	{"", "Articles and reader"},
	{"s", "star or unstar"},
	{"m", "mark read or unread"},
	{"o", "open in the browser"},
	{"y", "copy the link"},
	{"d d", "delete"},
	{"R", "refresh the article's site"},
	{"", "Reader"},
	{"j k space b", "scroll"},
	{"n p", "next / previous article"},
	{"i tab", "show or hide the side panel"},
	{"esc q", "back"},
	{"", "Sites"},
	{"enter", "list the site's articles"},
	{"R", "refresh the site"},
}

func (m *Model) helpView() string {
	// Two columns of sections, split before "Articles and reader", so the
	// help fits a 24-line terminal.
	split := 0
	for i, kv := range helpKeys {
		if kv[0] == "" && kv[1] == "Articles and reader" {
			split = i
		}
	}
	column := func(keys [][2]string) string {
		var b strings.Builder
		for _, kv := range keys {
			if kv[0] == "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(bold.Render(kv[1]) + "\n")
				continue
			}
			b.WriteString(keyStyle.Render(padRight(kv[0], 12)) + " " + kv[1] + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	cols := lipgloss.JoinHorizontal(lipgloss.Top, column(helpKeys[:split]), "    ", column(helpKeys[split:]))
	box := helpBoxStyle.Render(cols + "\n\n" + dim.Render("Press any key to close."))
	return lipgloss.Place(m.width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, box)
}

func shortDate(pub *time.Time, saved time.Time) string {
	t := saved
	if pub != nil && !pub.IsZero() {
		t = *pub
	}
	if t.IsZero() {
		return "      "
	}
	t = t.Local()
	if t.Year() == time.Now().Year() {
		return t.Format("Jan 02")
	}
	return t.Format("Jan'06")
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(oneLine(s), w, "…")
}

func padRight(s string, w int) string {
	if d := w - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// openBrowser opens a link with the platform's default handler.
func openBrowser(link string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", link)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
	default:
		cmd = exec.Command("xdg-open", link)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
