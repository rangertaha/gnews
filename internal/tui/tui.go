// SPDX-License-Identifier: MIT

// Package tui is a terminal reader for saved articles: newspaper tui.
//
// The articles are a table that loads more rows as you scroll. Selecting a
// row slides a reading pane in from the right; the table stays beside it, so
// moving through the rows previews each article.
package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/service"
	"github.com/rangertaha/newspaper/store"
)

const (
	// pageSize is how many rows the table loads at a time.
	pageSize = 100
	// prefetch: the next page loads when the cursor is this close to the
	// last loaded row, so scrolling rarely waits.
	prefetch = 30
	// slideFrames and slideFrame set the pane's slide animation.
	slideFrames = 6
	slideFrame  = 16 * time.Millisecond
	// wideScreen is the width from which the pane opens beside the table;
	// below it the pane covers the screen.
	wideScreen = 100
	// readerMaxText caps the article's line length.
	readerMaxText = 96
)

type tab int

const (
	tabArticles tab = iota
	tabSites
	tabServers
	tabCount // the number of screens
)

// prefixKeys start a two-key sequence, as in Vim.
var prefixKeys = map[string]bool{"g": true, "y": true, "ctrl+w": true}

// sequences maps "first second" to the key it acts as.
var sequences = map[string]string{
	"g g":           "home",
	"g t":           "next-tab",
	"g T":           "prev-tab",
	"y y":           "yank",
	"ctrl+w h":      "window-left",
	"ctrl+w left":   "window-left",
	"ctrl+w l":      "window-right",
	"ctrl+w right":  "window-right",
	"ctrl+w w":      "window-next",
	"ctrl+w ctrl+w": "window-next",
}

// switchTab shows screen t, loading what it lists.
func (m *Model) switchTab(t tab) tea.Cmd {
	m.tab = t
	switch t {
	case tabSites:
		return m.loadSites()
	case tabServers:
		return m.loadServers()
	}
	return nil
}

type promptKind int

const (
	promptNone    promptKind = iota
	promptFilter             // "/": search words and site:, lang:, since:
	promptFetch              // "a": add an article by URL
	promptFind               // ":find": search the news, save the results
	promptCommand            // ":": a command line
)

// Model is the reader's state. Create it with New.
type Model struct {
	b      Backend
	ctx    context.Context
	width  int
	height int
	tab    tab
	help   bool

	// Table.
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

	// Servers: row 0 is all of them together.
	servers      []client.Status
	scope        string
	serverCursor int

	// Reading pane.
	pane      bool // open, or opening
	paneFocus bool // keys go to the pane rather than the table
	paneW     int  // current width; animates toward paneTarget
	sliding   bool // a slide frame is scheduled
	art       *store.Article
	vp        viewport.Model
	info      bool // keywords, entities and link after the text
	summary   bool // summary mode: summaries only, for skimming

	prompt promptKind
	input  textinput.Model

	status    string
	statusErr bool
	busy      string // what is running, e.g. "Fetching …"
	confirm   uint   // article ID waiting for a second "d"
	pending   string // the first key of a sequence: "g", "y" or "ctrl+w"
	helpTop   int    // first line of the help shown, when it scrolls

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
		b: b, ctx: ctx, width: 80, height: 24, info: true,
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
	serversMsg struct {
		servers []client.Status
		scope   string
	}
	articleMsg struct {
		art      *store.Article
		markRead bool // opened to read, not previewed
		err      error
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
		what       string
		run        *store.JobRun
		newSources int
		err        error
	}
	statusMsg struct {
		text string
		err  bool
	}
	slideMsg struct{}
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

// serverPing bounds how long the servers screen waits for each server.
const serverPing = 3 * time.Second

func (m *Model) loadServers() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, serverPing)
		defer cancel()
		list, scope := m.b.Servers(ctx)
		return serversMsg{list, scope}
	}
}

func (m *Model) loadArticle(id uint, markRead bool) tea.Cmd {
	return func() tea.Msg {
		a, err := m.b.Get(m.ctx, id)
		return articleMsg{a, markRead, err}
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
		return collectedMsg{what: what, run: run, err: err}
	}
}

func (m *Model) setStatus(text string, isErr bool) { m.status, m.statusErr = text, isErr }

// paneTarget is the width the pane slides to.
func (m *Model) paneTarget() int {
	if !m.pane {
		return 0
	}
	if m.width < wideScreen {
		return m.width
	}
	return max(m.width*3/5, 60)
}

// slide schedules the next animation frame if the pane is not at its width.
func (m *Model) slide() tea.Cmd {
	if m.sliding || m.paneW == m.paneTarget() {
		return nil
	}
	m.sliding = true
	return tea.Tick(slideFrame, func(time.Time) tea.Msg { return slideMsg{} })
}

// openPane opens (or keeps open) the pane on article id.
func (m *Model) openPane(id uint, focus, markRead bool) tea.Cmd {
	m.pane = true
	if focus {
		m.paneFocus = true
	}
	return tea.Batch(m.loadArticle(id, markRead), m.slide())
}

func (m *Model) closePane() tea.Cmd {
	m.pane, m.paneFocus = false, false
	return m.slide()
}

// Update handles a message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.paneW = m.paneTarget() // no animation on resize
		m.layoutPane()
		m.scrollTable()
		return m, nil

	case slideMsg:
		m.sliding = false
		target := m.paneTarget()
		step := max(m.width/slideFrames, 1)
		if m.paneW < target {
			m.paneW = min(m.paneW+step, target)
		} else {
			m.paneW = max(m.paneW-step, target)
		}
		if m.paneW == 0 {
			m.art = nil
		}
		m.layoutPane()
		return m, m.slide()

	case listMsg:
		m.loading = false
		if msg.err != nil {
			m.setStatus("Loading articles: "+msg.err.Error(), true)
			return m, nil
		}
		if msg.offset == 0 {
			m.items = msg.items
			if skipped := m.b.Skipped(); len(skipped) > 0 {
				m.setStatus("Left out, not answering: "+strings.Join(skipped, ", "), true)
			}
		} else if msg.offset == len(m.items) {
			m.items = append(m.items, msg.items...)
		}
		m.total = msg.total
		m.cursor = min(m.cursor, max(len(m.items)-1, 0))
		m.scrollTable()
		return m, m.maybeLoadMore()

	case sitesMsg:
		if msg.err != nil {
			m.setStatus("Loading sites: "+msg.err.Error(), true)
			return m, nil
		}
		m.sites = msg.sites
		m.siteCursor = min(m.siteCursor, max(len(m.sites)-1, 0))
		return m, nil

	case serversMsg:
		m.servers, m.scope = msg.servers, msg.scope
		m.serverCursor = min(m.serverCursor, len(m.servers))
		return m, nil

	case articleMsg:
		if msg.err != nil {
			m.setStatus("Opening article: "+msg.err.Error(), true)
			return m, nil
		}
		if !m.pane {
			return m, nil // closed while loading
		}
		if m.art == nil || m.art.ID != msg.art.ID {
			m.vp.GotoTop()
		}
		m.art = msg.art
		m.layoutPane()
		if msg.markRead && !m.art.Read {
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
			m.layoutPane()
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
		m.scrollTable()
		m.setStatus("Deleted", false)
		cmds := []tea.Cmd{m.loadSites()}
		if m.art != nil && m.art.ID == msg.id {
			if a := m.current(); a != nil {
				cmds = append(cmds, m.loadArticle(a.ID, false))
			} else {
				cmds = append(cmds, m.closePane())
			}
		}
		return m, tea.Batch(cmds...)

	case fetchedMsg:
		m.busy = ""
		if msg.err != nil {
			m.setStatus("Fetching: "+msg.err.Error(), true)
			return m, nil
		}
		m.setStatus("Saved "+msg.art.Title, false)
		m.pane, m.paneFocus, m.tab = true, true, tabArticles
		return m, tea.Batch(m.loadList(0), m.loadSites(), m.slide(),
			func() tea.Msg { return articleMsg{msg.art, true, nil} })

	case collectedMsg:
		m.busy = ""
		if msg.err != nil {
			m.setStatus(msg.what+": "+msg.err.Error(), true)
		} else {
			text := fmt.Sprintf("%s: %d found, %d new, %d saved, %d failed",
				msg.what, msg.run.Found, msg.run.New, msg.run.Saved, msg.run.Failed)
			if msg.newSources > 0 {
				text += fmt.Sprintf(", %d new sources", msg.newSources)
			}
			m.setStatus(text, msg.run.Failed > 0 && msg.run.Saved == 0)
		}
		return m, tea.Batch(m.loadList(0), m.loadSites())

	case statusMsg:
		m.setStatus(msg.text, msg.err)
		return m, nil

	case tea.MouseWheelMsg:
		return m, m.wheel(msg.Mouse())

	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())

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

// tableWidth is the screen left of the pane.
func (m *Model) tableWidth() int { return max(m.width-m.paneW, 0) }

// Screen rows: 0 header; then the body: table title, column heads, rows.
const (
	bodyTop     = 1
	tableRowTop = bodyTop + 2
)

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
	switch {
	case m.tab == tabServers:
		m.serverCursor = max(0, min(m.serverCursor+step, len(m.servers)))
	case m.tab == tabSites:
		m.moveSite(step)
	case m.paneW > 0 && ev.X >= m.tableWidth():
		if step < 0 {
			m.vp.ScrollUp(-step)
		} else {
			m.vp.ScrollDown(step)
		}
	default:
		return m.moveCursor(step, false)
	}
	return nil
}

// click selects the row under the mouse and opens it, or focuses the pane.
func (m *Model) click(ev tea.Mouse) tea.Cmd {
	if ev.Button != tea.MouseLeft || m.help || m.prompt != promptNone {
		return nil
	}
	if m.tab == tabSites {
		if i := m.siteTop + ev.Y - tableRowTop; ev.Y >= tableRowTop && i < len(m.sites) {
			m.siteCursor = i
		}
		return nil
	}
	if m.tab == tabServers {
		if i := ev.Y - tableRowTop; ev.Y >= tableRowTop && i <= len(m.servers) {
			m.serverCursor = i
			return m.useServer()
		}
		return nil
	}
	if m.paneW > 0 && ev.X >= m.tableWidth() {
		m.paneFocus = true
		return nil
	}
	if ev.Y < tableRowTop {
		return nil
	}
	i := m.top + (ev.Y-tableRowTop)/m.rowHeight()
	if i >= len(m.items) {
		return nil
	}
	m.cursor = i
	m.scrollTable()
	return tea.Batch(m.openPane(m.items[i].ID, true, true), m.maybeLoadMore())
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
		// Scroll keys scroll a help too long for the screen; any other
		// key closes it.
		switch k {
		case "j", "down", "ctrl+e":
			m.helpTop++
		case "k", "up", "ctrl+y":
			m.helpTop--
		case "ctrl+d", "space", "ctrl+f":
			m.helpTop += m.bodyHeight() / 2
		case "ctrl+u", "b", "ctrl+b":
			m.helpTop -= m.bodyHeight() / 2
		case "G":
			m.helpTop = len(helpKeys)
		default:
			m.help, m.helpTop = false, 0
		}
		return nil
	}
	if k != "d" {
		m.confirm = 0
	}
	if m.pending != "" {
		seq := m.pending + " " + k
		m.pending = ""
		var ok bool
		if k, ok = sequences[seq]; !ok {
			return nil // as Vim does: an unknown sequence does nothing
		}
	} else if prefixKeys[k] {
		m.pending = k
		return nil
	}
	switch k {
	case "?", "f1":
		m.help = true
		return nil
	case ":":
		return m.startPrompt(promptCommand, ":", "")
	case "1":
		return m.switchTab(tabArticles)
	case "2", "S":
		return m.switchTab(tabSites)
	case "3":
		return m.switchTab(tabServers)
	case "next-tab":
		return m.switchTab((m.tab + 1) % tabCount)
	case "prev-tab":
		return m.switchTab((m.tab + tabCount - 1) % tabCount)
	case "window-left", "ctrl+h":
		if m.tab == tabArticles {
			m.paneFocus = false
		}
		return nil
	case "window-right", "ctrl+l":
		if m.tab == tabArticles && m.pane && m.art != nil {
			m.paneFocus = true
		}
		return nil
	case "window-next":
		if m.tab == tabArticles && m.pane && m.art != nil {
			m.paneFocus = !m.paneFocus
		}
		return nil
	case "a":
		return m.startPrompt(promptFetch, "URL: ", "")
	case "/":
		return m.startPrompt(promptFilter, "/ ", m.filterString())
	case "z":
		m.summary = !m.summary
		m.layoutPane()
		m.scrollTable()
		if m.summary {
			m.setStatus("Summary mode: summaries only", false)
		} else {
			m.setStatus("Summary mode off", false)
		}
		return nil
	}
	switch {
	case m.tab == tabSites:
		return m.sitesKey(k)
	case m.tab == tabServers:
		return m.serversKey(k)
	case m.paneFocus && m.art != nil:
		return m.paneKey(k)
	}
	return m.tableKey(k)
}

func (m *Model) tableKey(k string) tea.Cmd {
	page := m.tableRows()
	switch k {
	case "q":
		if m.pane {
			return m.closePane()
		}
		return tea.Quit
	case "esc":
		if m.pane {
			return m.closePane()
		}
		if m.filterActive() {
			m.filter = Filter{Limit: pageSize}
			m.cursor, m.top = 0, 0
			m.setStatus("Filters cleared", false)
			return m.loadList(0)
		}
	case "j", "down":
		return m.moveCursor(1, false)
	case "k", "up":
		return m.moveCursor(-1, false)
	case "ctrl+d":
		return m.moveCursor(page/2, false)
	case "ctrl+u":
		return m.moveCursor(-page/2, false)
	case "space", "pgdown", "ctrl+f":
		return m.moveCursor(page, false)
	case "b", "pgup", "ctrl+b":
		return m.moveCursor(-page, false)
	case "home":
		return m.moveCursor(-len(m.items), false)
	case "G", "end":
		return m.moveCursor(len(m.items), false)
	case "n":
		return m.moveCursor(1, false)
	case "N":
		return m.moveCursor(-1, false)
	case "H", "M", "L":
		rows := min(page, len(m.items)-m.top)
		target := map[string]int{"H": m.top, "M": m.top + (rows-1)/2, "L": m.top + rows - 1}[k]
		return m.moveCursor(target-m.cursor, false)
	case "ctrl+e":
		if m.top+page < len(m.items) {
			m.top++
			if m.cursor < m.top {
				return m.moveCursor(m.top-m.cursor, false)
			}
		}
	case "ctrl+y":
		if m.top > 0 {
			m.top--
			if m.cursor >= m.top+page {
				return m.moveCursor(m.top+page-1-m.cursor, false)
			}
		}
	case "enter", "l", "right":
		if a := m.current(); a != nil {
			return m.openPane(a.ID, true, true)
		}
	case "tab":
		if m.pane && m.art != nil {
			m.paneFocus = true
		}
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

func (m *Model) paneKey(k string) tea.Cmd {
	switch k {
	case "q", "esc":
		return m.closePane()
	case "tab", "h", "left", "backspace":
		m.paneFocus = false
	case "j", "down", "ctrl+e":
		m.vp.ScrollDown(1)
	case "k", "up", "ctrl+y":
		m.vp.ScrollUp(1)
	case "space", "pgdown", "ctrl+f":
		m.vp.PageDown()
	case "b", "pgup", "ctrl+b":
		m.vp.PageUp()
	case "ctrl+d":
		m.vp.HalfPageDown()
	case "ctrl+u":
		m.vp.HalfPageUp()
	case "home":
		m.vp.GotoTop()
	case "G", "end":
		m.vp.GotoBottom()
	case "i":
		m.info = !m.info
		m.layoutPane()
	case "n", "N", "p":
		step := 1
		if k != "n" {
			step = -1
		}
		return m.moveCursor(step, true)
	default:
		a := m.art
		return m.articleKey(k, a.ID, a.URL, a.Title, a.Site, a.Read, a.Starred)
	}
	return nil
}

// articleKey handles the keys that act on one article, in the table and the
// pane.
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
	case "yank":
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
		m.tab = tabArticles
	case "j", "down":
		m.moveSite(1)
	case "k", "up":
		m.moveSite(-1)
	case "home":
		m.moveSite(-len(m.sites))
	case "G", "end":
		m.moveSite(len(m.sites))
	case "ctrl+d":
		m.moveSite((m.bodyHeight() - 2) / 2)
	case "ctrl+u":
		m.moveSite(-(m.bodyHeight() - 2) / 2)
	case "r":
		return m.loadSites()
	case "enter", "l", "right":
		if s := m.currentSite(); s != nil {
			m.filter = Filter{Limit: pageSize, Site: s.Site}
			m.cursor, m.top, m.tab = 0, 0, tabArticles
			return tea.Batch(m.loadList(0), m.closePane())
		}
	case "R":
		if s := m.currentSite(); s != nil {
			return m.collect("Refreshing "+s.Site, service.CollectRequest{Site: "https://" + s.Site})
		}
	}
	return nil
}

func (m *Model) serversKey(k string) tea.Cmd {
	switch k {
	case "q":
		return tea.Quit
	case "esc", "h", "left":
		m.tab = tabArticles
	case "j", "down":
		m.serverCursor = min(m.serverCursor+1, len(m.servers))
	case "k", "up":
		m.serverCursor = max(m.serverCursor-1, 0)
	case "home":
		m.serverCursor = 0
	case "G", "end":
		m.serverCursor = len(m.servers)
	case "r":
		return m.loadServers()
	case "enter", "l", "right":
		return m.useServer()
	}
	return nil
}

// useServer reads from the selected row: one server, or all of them.
func (m *Model) useServer() tea.Cmd {
	name, label := AllServers, "all servers"
	if m.serverCursor > 0 && m.serverCursor <= len(m.servers) {
		name = m.servers[m.serverCursor-1].Name
		label = name
	}
	if err := m.b.Use(name); err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	m.scope = name
	return m.useServerReset(label)
}

// useServerReset reloads everything after a change of server.
func (m *Model) useServerReset(label string) tea.Cmd {
	if label == AllServers {
		label = "all servers"
	}
	m.filter = Filter{Limit: pageSize}
	m.items, m.total, m.sites = nil, 0, nil
	m.cursor, m.top, m.tab, m.paneFocus = 0, 0, tabArticles, false
	m.setStatus("Reading from "+label, false)
	return tea.Batch(m.loadList(0), m.loadSites(), m.closePane())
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
	case promptCommand:
		return m.command(value)
	case promptFilter:
		f, err := parseFilter(value)
		if err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		f.Unread, f.Starred, f.Limit = m.filter.Unread, m.filter.Starred, pageSize
		m.filter = f
		m.cursor, m.top, m.tab, m.paneFocus = 0, 0, tabArticles, false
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
	case promptFind:
		if value == "" {
			return nil
		}
		what := "Find “" + value + "”"
		m.busy = what + " …"
		return func() tea.Msg {
			run, n, err := m.b.Find(m.ctx, value)
			return collectedMsg{what: what, run: run, newSources: n, err: err}
		}
	}
	return nil
}

// command runs a ":" command line.
func (m *Model) command(line string) tea.Cmd {
	name, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
	arg = strings.TrimSpace(arg)
	if n, err := strconv.Atoi(name); err == nil && m.tab == tabArticles { // :42 goes to row 42
		return m.moveCursor(n-1-m.cursor, false)
	}
	switch name {
	case "":
		return nil
	case "q", "q!", "qa", "qa!", "quit", "x", "wq":
		return tea.Quit
	case "h", "help":
		m.help = true
	case "e", "edit", "o", "open", "add":
		if arg == "" {
			return m.startPrompt(promptFetch, "URL: ", "")
		}
		return m.submit(promptFetch, arg)
	case "f", "find", "gnews", "news":
		if arg == "" {
			return m.startPrompt(promptFind, "Find news: ", "")
		}
		return m.submit(promptFind, arg)
	case "s", "search", "filter":
		return m.submit(promptFilter, arg)
	case "noh", "nohlsearch", "clear":
		m.filter = Filter{Limit: pageSize}
		m.cursor, m.top, m.tab = 0, 0, tabArticles
		m.setStatus("Filters cleared", false)
		return m.loadList(0)
	case "unread":
		m.filter.Unread, m.cursor, m.top, m.tab = !m.filter.Unread, 0, 0, tabArticles
		return m.loadList(0)
	case "watch", "w":
		m.filter.Watch, m.cursor, m.top, m.tab = arg, 0, 0, tabArticles
		if arg == "" {
			m.setStatus("Watch filter cleared", false)
		} else {
			m.setStatus("Articles watch “"+arg+"” matched", false)
		}
		return m.loadList(0)
	case "starred":
		m.filter.Starred, m.cursor, m.top, m.tab = !m.filter.Starred, 0, 0, tabArticles
		return m.loadList(0)
	case "articles":
		return m.switchTab(tabArticles)
	case "sites":
		return m.switchTab(tabSites)
	case "servers":
		return m.switchTab(tabServers)
	case "server":
		switch arg {
		case "":
			return m.switchTab(tabServers)
		case "all", "*":
			arg = AllServers
		}
		if err := m.b.Use(arg); err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		m.scope = arg
		m.serverCursor = 0
		return m.useServerReset(arg)
	case "r", "reload", "e!":
		m.setStatus("Reloaded", false)
		return tea.Batch(m.loadList(0), m.loadSites())
	case "set", "se":
		on := !strings.HasPrefix(arg, "no")
		switch strings.TrimPrefix(arg, "no") {
		case "summary":
			m.summary = on
		case "info":
			m.info = on
		default:
			m.setStatus("Unknown option: "+arg+" (summary, info)", true)
			return nil
		}
		m.layoutPane()
		m.scrollTable()
		return nil
	default:
		m.setStatus("Not a command: "+name+" (:help lists them)", true)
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

// moveCursor moves the table's selection. With the pane open the pane
// follows it: a preview, unless read is set (n and p in the pane).
func (m *Model) moveCursor(step int, read bool) tea.Cmd {
	if len(m.items) == 0 {
		return nil
	}
	old := m.cursor
	m.cursor = max(0, min(m.cursor+step, len(m.items)-1))
	m.scrollTable()
	cmds := []tea.Cmd{m.maybeLoadMore()}
	if m.pane && m.cursor != old {
		cmds = append(cmds, m.loadArticle(m.items[m.cursor].ID, read))
	}
	return tea.Batch(cmds...)
}

// maybeLoadMore loads the next page when the cursor nears the last row.
func (m *Model) maybeLoadMore() tea.Cmd {
	if m.loading || int64(len(m.items)) >= m.total || m.cursor < len(m.items)-prefetch {
		return nil
	}
	return m.loadList(len(m.items))
}

func (m *Model) moveSite(step int) {
	m.siteCursor = max(0, min(m.siteCursor+step, len(m.sites)-1))
	rows := m.bodyHeight() - 2
	if m.siteCursor < m.siteTop {
		m.siteTop = m.siteCursor
	} else if m.siteCursor >= m.siteTop+rows {
		m.siteTop = m.siteCursor - rows + 1
	}
}

// rowHeight is the lines one article takes in the table.
func (m *Model) rowHeight() int {
	if m.summary {
		return 3
	}
	return 1
}

// tableRows is how many rows fit under the title and column heads.
func (m *Model) tableRows() int { return max((m.bodyHeight()-2)/m.rowHeight(), 1) }

func (m *Model) scrollTable() {
	rows := m.tableRows()
	if m.cursor < m.top {
		m.top = m.cursor
	} else if m.cursor >= m.top+rows {
		m.top = m.cursor - rows + 1
	}
	m.top = max(0, min(m.top, max(len(m.items)-rows, 0)))
}

// bodyHeight is the screen minus the header, prompt/status and key lines.
func (m *Model) bodyHeight() int { return max(m.height-3, 1) }

// Styles.
var (
	accent    = lipgloss.Color("12")
	dimColor  = lipgloss.Color("8")
	starColor = lipgloss.Color("11")
	errColor  = lipgloss.Color("9")

	tabStyle     = lipgloss.NewStyle().Padding(0, 1)
	activeTab    = tabStyle.Bold(true).Foreground(accent).Underline(true)
	dim          = lipgloss.NewStyle().Foreground(dimColor)
	bold         = lipgloss.NewStyle().Bold(true)
	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(accent)
	selected     = lipgloss.NewStyle().Reverse(true)
	selectedIdle = lipgloss.NewStyle().Background(lipgloss.Color("237"))
	columnHead   = lipgloss.NewStyle().Bold(true).Foreground(dimColor)
	starStyle    = lipgloss.NewStyle().Foreground(starColor)
	unreadStyle  = lipgloss.NewStyle().Foreground(accent)
	errStyle     = lipgloss.NewStyle().Foreground(errColor)
	paneBorder   = lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderLeft(true).PaddingLeft(1)
	helpBoxStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 2)
	keyStyle     = lipgloss.NewStyle().Foreground(accent).Bold(true)
)

// View renders the screen.
func (m *Model) View() tea.View {
	var body string
	switch {
	case m.help:
		body = m.helpView()
	case m.tab == tabSites:
		body = m.sitesView()
	case m.tab == tabServers:
		body = m.serversView()
	default:
		body = m.articlesView()
	}
	h := m.bodyHeight()
	body = lipgloss.NewStyle().Height(h).MaxHeight(h).Render(body)
	v := tea.NewView(lipgloss.JoinVertical(lipgloss.Left, m.headerView(), body, m.statusView(), m.keysView()))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "newspaper"
	return v
}

func (m *Model) headerView() string {
	tabView := func(t tab, label string) string {
		if m.tab == t {
			return activeTab.Render(label)
		}
		return tabStyle.Render(label)
	}
	left := bold.Render(" newspaper ") + tabView(tabArticles, "1 Articles") + tabView(tabSites, "2 Sites") + tabView(tabServers, "3 Servers")
	right := dim.Render(truncate(m.b.Location(), max(m.width-lipgloss.Width(left)-2, 0)) + " ")
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) statusView() string {
	if m.pending != "" && m.prompt == promptNone { // like Vim's showcmd
		return dim.Render(fmt.Sprintf("%*s", max(m.width-1, 1), m.pending))
	}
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
	case m.prompt == promptCommand:
		keys = "q quit · e URL · find WORDS · server NAME|all · set [no]summary · 42 go to row · help · esc cancel"
	case m.prompt != promptNone:
		keys = "enter go · esc cancel"
	case m.tab == tabSites:
		keys = "enter list articles · R refresh site · r reload · esc back · ? help"
	case m.tab == tabServers:
		keys = "enter read from it · r check again · esc back · ? help"
	case m.paneFocus && m.art != nil:
		keys = fmt.Sprintf("%3.0f%% · j/k scroll · n/N next/prev · h table · i info · s star · m read · o browser · esc close · ? help",
			m.vp.ScrollPercent()*100)
	case m.pane:
		keys = "j/k preview · l read · ctrl+w w pane · esc close · s star · m read · dd delete · / search · ? help"
	default:
		keys = "j/k move · l read · / search · : command · u unread · * starred · s star · a add URL · gt next screen · ? help · q quit"
	}
	return dim.Render(truncate(keys, m.width))
}

// articlesView is the table, with the pane beside it when open.
func (m *Model) articlesView() string {
	table := m.tableView(m.tableWidth())
	if m.paneW == 0 {
		return table
	}
	pane := m.paneView(m.paneW)
	if m.tableWidth() == 0 {
		return pane
	}
	table = lipgloss.NewStyle().Width(m.tableWidth()).MaxWidth(m.tableWidth()).Render(table)
	return lipgloss.JoinHorizontal(lipgloss.Top, table, pane)
}

// columns are the table's column widths for a table w wide.
type columns struct{ date, site, title, words int }

func (m *Model) columns(w int) columns {
	c := columns{date: 6, site: 18, words: 6}
	// mark, spaces between columns, margins: 1+1 + 1+1+1+1 + 1
	rest := w - 7
	switch {
	case rest-c.date-c.site-c.words >= 30:
	case rest-c.date-c.words >= 24:
		c.site = 0
	default:
		c.site, c.words = 0, 0
	}
	c.title = max(rest-c.date-c.site-c.words, 8)
	return c
}

func (m *Model) tableView(w int) string {
	if w == 0 {
		return ""
	}
	if len(m.items) == 0 {
		switch {
		case m.loading:
			return dim.Render("  Loading …")
		case m.filterActive():
			return dim.Render("  No articles match. Press esc to clear the filters.")
		default:
			return dim.Render(wrapIndent("No articles yet. Type :e URL to add one, or :find WORDS to search the news; "+
				"the server then crawls their sites too.", w-2, "  "))
		}
	}
	c := m.columns(w)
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
	pos := fmt.Sprintf("%d/%d", m.cursor+1, m.total)
	head := " " + truncate(title, w-lipgloss.Width(pos)-3)
	head = dim.Render(head + strings.Repeat(" ", max(w-lipgloss.Width(head)-lipgloss.Width(pos)-1, 1)) + pos)

	var b strings.Builder
	b.WriteString(head + "\n")
	b.WriteString(columnHead.Render(m.rowText(c, " ", "Date", "Site", "Title", "Words")) + "\n")
	rows := m.tableRows()
	end := min(m.top+rows, len(m.items))
	for i := m.top; i < end; i++ {
		b.WriteString(m.row(c, &m.items[i], i == m.cursor))
		b.WriteByte('\n')
	}
	if end == len(m.items) && int64(len(m.items)) < m.total && end-m.top < rows {
		b.WriteString(dim.Render("   Loading more …") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// rowText lays out one row's cells; empty columns are left out.
func (m *Model) rowText(c columns, mark, date, site, title, words string) string {
	var b strings.Builder
	b.WriteString(" " + mark + " " + padRight(truncate(date, c.date), c.date) + " ")
	if c.site > 0 {
		b.WriteString(padRight(truncate(site, c.site), c.site) + " ")
	}
	b.WriteString(padRight(truncate(title, c.title), c.title))
	if c.words > 0 {
		b.WriteString(" " + padLeft(words, c.words-1))
	}
	return b.String() + " "
}

func (m *Model) row(c columns, a *service.ArticleSummary, sel bool) string {
	mark := " "
	switch {
	case a.Starred:
		mark = "★"
	case !a.Read:
		mark = "●"
	}
	date := shortDate(a.PublishDate, a.SavedAt)
	words := fmt.Sprint(a.WordCount)
	var line string
	switch {
	case sel && m.paneFocus:
		line = selectedIdle.Render(m.rowText(c, mark, date, a.Site, a.Title, words))
	case sel:
		line = selected.Render(m.rowText(c, mark, date, a.Site, a.Title, words))
	default:
		switch mark {
		case "★":
			mark = starStyle.Render(mark)
		case "●":
			mark = unreadStyle.Render(mark)
		}
		var b strings.Builder
		b.WriteString(" " + mark + " " + dim.Render(padRight(date, c.date)) + " ")
		if c.site > 0 {
			b.WriteString(dim.Render(padRight(truncate(a.Site, c.site), c.site)) + " ")
		}
		b.WriteString(padRight(truncate(a.Title, c.title), c.title))
		if c.words > 0 {
			b.WriteString(" " + dim.Render(padLeft(words, c.words-1)))
		}
		line = b.String() + " "
	}
	if !m.summary {
		return line
	}
	sum := a.Summary
	if sum == "" {
		sum = "(no summary)"
	}
	w := max(c.date+c.site+c.title+c.words, 10)
	lines := strings.SplitN(ansi.Wrap(oneLine(sum), w, ""), "\n", 3)
	if len(lines) > 2 {
		lines = lines[:2]
		lines[1] = truncate(lines[1]+" …", w)
	}
	for len(lines) < 2 {
		lines = append(lines, "")
	}
	return line + "\n" + dim.Render("   "+lines[0]) + "\n" + dim.Render("   "+lines[1])
}

// paneTextWidth is the article's line length in a pane w wide.
func paneTextWidth(w int) int { return max(min(w-3, readerMaxText), 10) }

// layoutPane sizes the viewport and renders the article into it.
func (m *Model) layoutPane() {
	if m.art == nil || m.paneW == 0 {
		return
	}
	// Lay out for the pane's final width, so the text does not rewrap while
	// the pane slides in.
	w := paneTextWidth(max(m.paneTarget(), m.paneW))
	m.vp.SetWidth(w)
	m.vp.SetHeight(max(m.bodyHeight()-lipgloss.Height(m.paneHeader(w))-1, 1))
	m.vp.SetContent(m.paneBody(w))
}

func (m *Model) paneHeader(w int) string {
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
	return titleStyle.Render(ansi.Wrap(a.Title, w, "")) + "\n" + dim.Render(ansi.Wrap(strings.Join(meta, " · "), w, ""))
}

func (m *Model) paneBody(w int) string {
	a := m.art
	var body string
	switch {
	case m.summary && a.Summary != "":
		body = ansi.Wrap(a.Summary, w, "")
	case m.summary:
		body = dim.Render("No summary for this article. Press z to show the text.")
	default:
		text := a.Text
		if text == "" {
			text = a.Description
		}
		if text == "" {
			body = dim.Render("No text was extracted. Press o to open it in the browser.")
			break
		}
		var paras []string
		for _, p := range strings.Split(text, "\n") {
			if p = strings.TrimSpace(p); p != "" {
				paras = append(paras, ansi.Wrap(p, w, ""))
			}
		}
		body = strings.Join(paras, "\n\n")
	}
	if m.info {
		if info := m.infoView(w); info != "" {
			body += "\n\n" + dim.Render(strings.Repeat("─", min(w, 40))) + "\n" + info
		}
	}
	return body
}

// infoView is the summary, keywords, entities and link, after the text.
func (m *Model) infoView(w int) string {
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
			if len(names) > 10 {
				names = names[:10]
			}
			eb.WriteString(ansi.Wrap(dim.Render(strings.ToLower(t)+": ")+strings.Join(names, ", "), w, "") + "\n")
		}
		section("Entities", strings.TrimRight(eb.String(), "\n"))
	}
	section("Link", dim.Render(ansi.Hardwrap(a.URL, w, false)))
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) paneView(w int) string {
	h := m.bodyHeight()
	border := paneBorder.BorderForeground(dimColor)
	if m.paneFocus {
		border = paneBorder.BorderForeground(accent)
	}
	var content string
	if m.art == nil {
		content = dim.Render("Loading …")
	} else {
		tw := paneTextWidth(max(m.paneTarget(), w))
		content = m.paneHeader(tw) + "\n\n" + m.vp.View()
	}
	// While sliding, the pane is narrower than its text: clip, don't rewrap.
	inner := max(w-2, 1)
	lines := strings.Split(content, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, inner, "")
	}
	return border.Width(w).Height(h).MaxHeight(h).Render(strings.Join(lines, "\n"))
}

func (m *Model) serversView() string {
	var b strings.Builder
	b.WriteString(dim.Render(fmt.Sprintf(" %d servers · client.yaml", len(m.servers))) + "\n")
	b.WriteString(columnHead.Render(fmt.Sprintf("   %-16s %-44s %s ", "Server", "Address", "State")) + "\n")
	mark := func(on bool) string {
		if on {
			return "●"
		}
		return " "
	}
	rows := []string{fmt.Sprintf(" %s %-16s %-44s %s ", mark(m.scope == AllServers), "All servers", "one list, each article once", "")}
	for _, st := range m.servers {
		state := unreadStyle.Render(fmt.Sprintf("up %dms", st.Latency.Milliseconds()))
		if st.Err != nil {
			state = errStyle.Render("down: " + truncate(st.Err.Error(), max(m.width-70, 10)))
		}
		addr := st.URL
		if st.Target != "" && st.Target != st.URL {
			addr = st.URL + " → " + st.Target
		}
		rows = append(rows, fmt.Sprintf(" %s %-16s %-44s ", mark(m.scope == st.Name), truncate(st.Name, 16), truncate(addr, 44))+state)
	}
	if len(m.servers) == 0 {
		rows = append(rows, dim.Render("   Checking …"))
	}
	for i, line := range rows {
		if i == m.serverCursor {
			line = selected.Render(ansi.Strip(line))
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *Model) sitesView() string {
	if len(m.sites) == 0 {
		return dim.Render("  No sites yet.")
	}
	var b strings.Builder
	b.WriteString(dim.Render(fmt.Sprintf(" %d sites", len(m.sites))) + "\n")
	b.WriteString(columnHead.Render(fmt.Sprintf(" %-32s %9s %8s  %-16s ", "Site", "Articles", "Unread", "Latest")) + "\n")
	rows := m.bodyHeight() - 2
	end := min(m.siteTop+rows, len(m.sites))
	for i := m.siteTop; i < end; i++ {
		s := m.sites[i]
		latest := ""
		if !s.Latest.IsZero() {
			latest = s.Latest.Local().Format("2006-01-02 15:04")
		}
		line := fmt.Sprintf(" %-32s %9d %8d  %-16s ", truncate(s.Site, 32), s.Articles, s.Unread, latest)
		if i == m.siteCursor {
			line = selected.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

var helpKeys = [][2]string{
	{"", "Everywhere"},
	{"1 2 3 gt gT", "articles / sites / servers; next / previous"},
	{"/", "search: words, site:, lang:, since:YYYY-MM-DD"},
	{":", "command line: :q, :e URL, :find WORDS, :server NAME"},
	{"a", "add an article by URL"},
	{"z", "summary mode: summaries only"},
	{"? F1", "this help"},
	{"^c", "quit"},
	{"", "Table"},
	{"j k ↓ ↑", "move (the open pane follows)"},
	{"^d ^u", "half a page down / up"},
	{"^f ^b", "a page down / up (also space b)"},
	{"gg G", "first / last"},
	{"H M L", "top / middle / bottom of the screen"},
	{"^e ^y", "scroll a line"},
	{"l enter click", "read in the pane"},
	{"^w w ^l", "to the pane"},
	{"u *", "only unread / only starred"},
	{"esc", "close the pane, then clear filters"},
	{"r", "reload"},
	{"", "Table and pane"},
	{"s", "star or unstar"},
	{"m", "mark read or unread"},
	{"o", "open in the browser"},
	{"yy", "copy the link"},
	{"dd", "delete"},
	{"R", "refresh the article's site"},
	{"", "Pane"},
	{"j k ^d ^u", "scroll"},
	{"gg G", "top / bottom"},
	{"n N", "next / previous article"},
	{"i", "show or hide keywords and entities"},
	{"h ^w h", "back to the table"},
	{"esc q", "close"},
	{"", "Sites and servers"},
	{"l enter", "open the site or server"},
	{"h esc", "back"},
	{"R", "refresh the site"},
}

func (m *Model) helpView() string {
	// Two columns, split before "Table and pane", so the help fits a
	// 24-line terminal.
	split := 0
	for i, kv := range helpKeys {
		if kv[0] == "" && kv[1] == "Table and pane" {
			split = i
		}
	}
	column := func(keys [][2]string) string {
		w := 0
		for _, kv := range keys {
			w = max(w, lipgloss.Width(kv[0]))
		}
		var b strings.Builder
		for _, kv := range keys {
			if kv[0] == "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(bold.Render(kv[1]) + "\n")
				continue
			}
			b.WriteString(keyStyle.Render(padRight(kv[0], w)) + "  " + kv[1] + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	cols := lipgloss.JoinHorizontal(lipgloss.Top, column(helpKeys[:split]), "    ", column(helpKeys[split:]))
	footer := "Press any key to close."
	if lipgloss.Width(cols)+helpBoxStyle.GetHorizontalFrameSize() > m.width {
		// Too narrow for two columns: one column that scrolls.
		lines := strings.Split(column(helpKeys), "\n")
		rows := max(m.bodyHeight()-helpBoxStyle.GetVerticalFrameSize()-2, 1)
		m.helpTop = max(0, min(m.helpTop, len(lines)-rows))
		end := min(m.helpTop+rows, len(lines))
		cols = strings.Join(lines[m.helpTop:end], "\n")
		footer = fmt.Sprintf("%d–%d of %d · j/k ^d/^u scroll · any other key closes", m.helpTop+1, end, len(lines))
	}
	box := helpBoxStyle.Render(cols + "\n\n" + dim.Render(footer))
	return lipgloss.Place(m.width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, box)
}

func shortDate(pub *time.Time, saved time.Time) string {
	t := saved
	if pub != nil && !pub.IsZero() {
		t = *pub
	}
	if t.IsZero() {
		return ""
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

func padLeft(s string, w int) string {
	if d := w - lipgloss.Width(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func wrapIndent(s string, w int, indent string) string {
	lines := strings.Split(ansi.Wrap(s, max(w-len(indent), 10), ""), "\n")
	for i := range lines {
		lines[i] = indent + lines[i]
	}
	return strings.Join(lines, "\n")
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
