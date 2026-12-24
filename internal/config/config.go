// Package config holds narada's paths and its settings file
// (~/.config/narada/config.toml). Every setting has a default, so a
// missing file is a valid configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Paths, following the XDG base directories. NARADA_HOME, when set, puts
// all of them under one folder (tests and `narada demo` use it).
type Paths struct {
	Config string // config.toml, client.json
	Data   string // cache.db
	State  string // agent.log, sections.json
	Cache  string // media: photos and files shown in the screen
}

func DefaultPaths() Paths {
	if h := os.Getenv("NARADA_HOME"); h != "" {
		return Paths{Config: filepath.Join(h, "config"), Data: filepath.Join(h, "data"), State: filepath.Join(h, "state"), Cache: filepath.Join(h, "cache")}
	}
	home, _ := os.UserHomeDir()
	env := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return filepath.Join(home, def)
	}
	return Paths{
		Config: filepath.Join(env("XDG_CONFIG_HOME", ".config"), "narada"),
		Data:   filepath.Join(env("XDG_DATA_HOME", ".local/share"), "narada"),
		State:  filepath.Join(env("XDG_STATE_HOME", ".local/state"), "narada"),
		Cache:  filepath.Join(env("XDG_CACHE_HOME", ".cache"), "narada"),
	}
}

func (p Paths) Ensure() error {
	for _, d := range []string{p.Config, p.Data, p.State, p.Cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func (p Paths) ConfigFile() string { return filepath.Join(p.Config, "config.toml") }
func (p Paths) ClientFile() string { return filepath.Join(p.Config, "client.json") }

// AccountClientFile is the OAuth client an account signs in with: its own
// client-<account>.json when one is installed (e.g. a personal Gmail on a
// personal Cloud project), else the shared client.json.
func (p Paths) AccountClientFile(account string) string {
	if account != "" {
		f := filepath.Join(p.Config, "client-"+account+".json")
		if _, err := os.Stat(f); err == nil {
			return f
		}
	}
	return p.ClientFile()
}
func (p Paths) DB() string       { return filepath.Join(p.Data, "cache.db") }
func (p Paths) AgentLog() string { return filepath.Join(p.State, "agent.log") }

// Send policies for messages an agent asks to send.
const (
	PolicyConfirm       = "confirm"        // every agent send waits for your OK
	PolicyKnownContacts = "known-contacts" // replies to people you've written to go straight out
	PolicyAllow         = "allow"          // agent sends to known people go straight out
	// PolicyTrust: agents send without asking, unless you told them to
	// ask first (they pass ask_first); each send still waits
	// agent_undo_seconds with a notification that can cancel it
	PolicyTrust = "trust"
)

type Section struct {
	Name  string `toml:"name"`
	Label string `toml:"label"` // a Gmail label id: INBOX, STARRED, UNREAD, or a user label's id
	Query string `toml:"query"` // a Gmail search, run on the server at every sync
	Today bool   `toml:"today"` // only threads with a message from today
}

type Colors struct {
	Accent  string `toml:"accent"`
	Accent2 string `toml:"accent2"`
	Text    string `toml:"text"`
	Subtle  string `toml:"subtle"`
	Muted   string `toml:"muted"`
	Surface string `toml:"surface"`
	Border  string `toml:"border"`
	Base    string `toml:"base"`
	Mantle  string `toml:"mantle"`
	Green   string `toml:"green"`
	Yellow  string `toml:"yellow"`
	Red     string `toml:"red"`
	Blue    string `toml:"blue"`
	Peach   string `toml:"peach"`
	// the rest of the palette: people's colours, and what each colour means
	// (a link is sky, a mention pink, a file yellow, Chat teal)
	Crust     string `toml:"crust"`
	Surface1  string `toml:"surface1"`
	Overlay0  string `toml:"overlay0"`
	Teal      string `toml:"teal"`
	Sky       string `toml:"sky"`
	Sapphire  string `toml:"sapphire"`
	Pink      string `toml:"pink"`
	Mauve     string `toml:"mauve"`
	Lavender  string `toml:"lavender"`
	Flamingo  string `toml:"flamingo"`
	Rosewater string `toml:"rosewater"`
	Maroon    string `toml:"maroon"`
}

type Config struct {
	// Warnings: settings that couldn't be read and fell back to their
	// defaults (doctor shows them)
	Warnings    []string `toml:"-"`
	SendPolicy  string   `toml:"send_policy"`
	UndoSeconds int      `toml:"undo_seconds"`
	// AgentUndoSeconds: the least an agent's send waits before going out
	// when it didn't ask you (chat included), so its notification can
	// cancel it
	AgentUndoSeconds int `toml:"agent_undo_seconds"`
	// ChatUndoSeconds is the undo window for chat messages: none by
	// default, chat should feel instant
	ChatUndoSeconds int      `toml:"chat_undo_seconds"`
	MailInterval    duration `toml:"mail_interval"`
	ChatInterval    duration `toml:"chat_interval"`
	InitialDays     int      `toml:"initial_days"`
	// Keep is how much older mail to download in the background: "all"
	// (default), or an age like "1y", "6m", "90d"; "none" stops at the
	// first sync
	Keep string `toml:"keep"`
	// OlderPage is how many older threads "load older" fetches at a time
	OlderPage int `toml:"older_page"`
	// ReadAfter: a mail, chat or WhatsApp chat shown on the screen this
	// long is marked read/seen, as when you open it (0: only when opened)
	ReadAfter duration `toml:"read_after"`
	// ScrollLines is how far Ctrl+j / Ctrl+k scroll what's open (3)
	ScrollLines int `toml:"scroll_lines"`
	// Images: how photos show in the screen: "auto" (kitty's graphics
	// where the terminal speaks them, else coloured blocks), "kitty",
	// "blocks" or "off"
	Images string `toml:"images"`
	// ListStyle: how the lists draw an item: "panel" (rows on one panel,
	// the picked one a rounded card in the tab's colour) or "cards" (a box each)
	ListStyle string `toml:"list_style"`
	// ChatList: the old name, from v0.3.0 ("cards" still means cards)
	ChatList string `toml:"chat_list"`
	// NerdFont draws round avatars and icons with Nerd Font glyphs
	NerdFont   bool `toml:"nerd_font"`
	MaxThreads int  `toml:"max_threads"`
	Notify     bool `toml:"notify"`
	// WhatsAppPerHour caps WhatsApp sends (yours and agents') an hour: a
	// linked device that sends a lot risks the account
	WhatsAppPerHour int      `toml:"whatsapp_per_hour"`
	AICommand       []string `toml:"ai_command"`
	Editor          string   `toml:"editor"`
	// Compose is "screen" (the built-in compose screen) or "editor"
	// (write the whole mail in $EDITOR)
	Compose  string    `toml:"compose"`
	Sections []Section `toml:"section"`
	Colors   Colors    `toml:"colors"`
	// MessageBoxVim: Esc while writing goes to the box's own NORMAL (h l w
	// b, x dw cw, u…); a second Esc leaves the box. Default on.
	MessageBoxVim *bool `toml:"message_box_vim"`
	// Keys binds your own keys: [keys.normal] "gh" = "go.inbox" (Vim's
	// notation: <C-j>, <Space>, <CR>; the action names are :map's)
	Keys Keys `toml:"keys"`
	// Include is a theme file read after this one (varna writes
	// ~/.local/state/varna/narada.toml); its [colors] win.
	Include string `toml:"include"`
}

// BoxVim says whether the message box has its own NORMAL (default yes).
func (c Config) BoxVim() bool { return c.MessageBoxVim == nil || *c.MessageBoxVim }

// Keys is config.toml's [keys]: keys → action, per mode (NORMAL only).
type Keys struct {
	Normal map[string]string `toml:"normal"`
}

// duration is a length of time in config.toml: "1s", "500ms", "2m" (a
// bare number is seconds). One that can't be read keeps the default and
// says so (Config.Warnings) instead of stopping narada.
type duration struct {
	time.Duration
	bad string // what was written, when it couldn't be read
}

func (d *duration) UnmarshalTOML(v any) error {
	switch x := v.(type) {
	case string:
		p, err := time.ParseDuration(strings.TrimSpace(x))
		if err != nil {
			if n, nerr := strconv.ParseFloat(strings.TrimSpace(x), 64); nerr == nil {
				p, err = time.Duration(n*float64(time.Second)), nil
			}
		}
		if err != nil {
			d.bad = fmt.Sprintf("%q", x)
			return nil
		}
		d.Duration = p
	case int64:
		d.Duration = time.Duration(x) * time.Second
	case float64:
		d.Duration = time.Duration(x * float64(time.Second))
	default:
		d.bad = fmt.Sprint(v)
	}
	return nil
}

// shortDuration writes a length of time the way config.toml takes it,
// without Go's trailing zeros ("1m", not "1m0s").
func shortDuration(d time.Duration) string {
	out := d.String()
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

func (d duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func Default() Config {
	return Config{
		SendPolicy:       PolicyConfirm,
		UndoSeconds:      10,
		AgentUndoSeconds: 10,
		MailInterval:     duration{Duration: 60 * time.Second},
		ChatInterval:     duration{Duration: 30 * time.Second},
		InitialDays:      30,
		Keep:             "none",
		OlderPage:        10,
		ReadAfter:        duration{Duration: time.Second},
		ScrollLines:      3,
		NerdFont:         true,
		MaxThreads:       150,
		Notify:           false,
		AICommand:        []string{"claude", "-p"},
		WhatsAppPerHour:  30,
		Sections: []Section{
			{Name: "Inbox", Label: "INBOX"},
			{Name: "Today", Label: "INBOX", Today: true},
			{Name: "Unread", Label: "UNREAD"},
			{Name: "Starred", Label: "STARRED"},
			{Name: "Sent", Label: "SENT"},
			{Name: "Scheduled", Label: "SCHEDULED"}, // waiting in narada's outbox, not a Gmail label
		},
		// Catppuccin Mocha, the fallback when no theme is included.
		Colors: Colors{
			Accent: "#74c7ec", Accent2: "#cba6f7", Text: "#cdd6f4", Subtle: "#a6adc8", Muted: "#7f849c",
			Surface: "#313244", Border: "#585b70", Base: "#1e1e2e", Mantle: "#181825", Green: "#a6e3a1", Yellow: "#f9e2af",
			Red: "#f38ba8", Blue: "#89b4fa", Peach: "#fab387",
			Crust: "#11111b", Surface1: "#45475a", Overlay0: "#6c7086", Teal: "#94e2d5", Sky: "#89dceb", Sapphire: "#74c7ec",
			Pink: "#f5c2e7", Mauve: "#cba6f7", Lavender: "#b4befe", Flamingo: "#f2cdcd", Rosewater: "#f5e0dc", Maroon: "#eba0ac",
		},
	}
}

// Load reads the config file over the defaults. A missing file is fine.
func Load(p Paths) (Config, error) {
	c := Default()
	applyVarna(&c.Colors) // the desktop theme; the file's [colors] win
	sections := c.Sections
	c.Sections = nil
	if _, err := toml.DecodeFile(p.ConfigFile(), &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		d := Default()
		applyVarna(&d.Colors)
		return d, fmt.Errorf("%s: %w", p.ConfigFile(), err)
	}
	if len(c.Sections) == 0 {
		c.Sections = sections
	}
	dd := Default()
	for _, f := range []struct {
		name string
		v    *duration
		def  duration
	}{{"mail_interval", &c.MailInterval, dd.MailInterval}, {"chat_interval", &c.ChatInterval, dd.ChatInterval}, {"read_after", &c.ReadAfter, dd.ReadAfter}} {
		switch {
		case f.v.bad != "":
			c.Warnings = append(c.Warnings, fmt.Sprintf("%s = %s isn't a length of time like \"1s\" or \"500ms\"; using %s", f.name, f.v.bad, shortDuration(f.def.Duration)))
			*f.v = f.def
		case f.v.Duration < 0:
			c.Warnings = append(c.Warnings, fmt.Sprintf("%s = %q can't be less than nothing; using %s", f.name, f.v.Duration.String(), shortDuration(f.def.Duration)))
			*f.v = f.def
		}
	}
	if c.Include != "" {
		inc := expand(c.Include)
		var theme struct {
			Colors Colors `toml:"colors"`
		}
		if _, err := toml.DecodeFile(inc, &theme); err == nil {
			mergeColors(&c.Colors, theme.Colors)
		}
	}
	switch c.SendPolicy {
	case PolicyConfirm, PolicyKnownContacts, PolicyAllow, PolicyTrust:
	default:
		return c, fmt.Errorf("send_policy %q: use confirm, known-contacts, allow or trust", c.SendPolicy)
	}
	// nonsense values fall back to the defaults (a 0 interval would sync
	// non-stop; 0 threads would sync nothing)
	d := Default()
	if c.MailInterval.Duration < 10*time.Second {
		c.MailInterval = d.MailInterval
	}
	if c.ChatInterval.Duration < 5*time.Second {
		c.ChatInterval = d.ChatInterval
	}
	if c.MaxThreads <= 0 {
		c.MaxThreads = d.MaxThreads
	}
	if c.InitialDays <= 0 {
		c.InitialDays = d.InitialDays
	}
	if c.AgentUndoSeconds < 0 {
		c.AgentUndoSeconds = 0
	}
	if c.ChatUndoSeconds < 0 {
		c.ChatUndoSeconds = 0
	}
	if c.ReadAfter.Duration < 0 {
		c.ReadAfter = d.ReadAfter
	}
	if c.OlderPage <= 0 {
		c.OlderPage = 10
	}
	if c.ScrollLines <= 0 {
		c.ScrollLines = 3
	}
	if c.ListStyle == "" && c.ChatList == "cards" {
		c.ListStyle = "cards"
	}
	if c.ListStyle != "cards" {
		c.ListStyle = "panel"
	}
	if c.UndoSeconds < 0 {
		c.UndoSeconds = 0
	}
	if len(c.AICommand) == 0 {
		c.AICommand = Default().AICommand
	}
	if c.WhatsAppPerHour <= 0 {
		c.WhatsAppPerHour = Default().WhatsAppPerHour
	}
	return c, nil
}

func mergeColors(dst *Colors, src Colors) {
	set := func(d *string, s string) {
		if s != "" {
			*d = s
		}
	}
	set(&dst.Accent, src.Accent)
	set(&dst.Accent2, src.Accent2)
	set(&dst.Text, src.Text)
	set(&dst.Subtle, src.Subtle)
	set(&dst.Muted, src.Muted)
	set(&dst.Surface, src.Surface)
	set(&dst.Border, src.Border)
	set(&dst.Base, src.Base)
	set(&dst.Mantle, src.Mantle)
	set(&dst.Green, src.Green)
	set(&dst.Yellow, src.Yellow)
	set(&dst.Red, src.Red)
	set(&dst.Blue, src.Blue)
	set(&dst.Peach, src.Peach)
}

func expand(p string) string {
	if len(p) > 1 && p[:2] == "~/" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return os.ExpandEnv(p)
}

// Example is what `narada config` prints and what the README shows.
const Example = `# ~/.config/narada/config.toml -- every line is optional.

# What happens when an AI agent asks to send:
#   "confirm"        every send waits for your OK (default)
#   "known-contacts" replies to people you've written to go straight out
#   "allow"          sends to people you've written to go straight out
#   "trust"          agents send without asking, unless you told them to
#                    ask you first; you get a notification with Cancel
# Except with "trust", a recipient you've never written to always asks.
send_policy = "confirm"
agent_undo_seconds = 10  # an agent's send that didn't ask waits at least this long

undo_seconds  = 10     # every mail waits this long; u (or Ctrl+c) cancels
chat_undo_seconds = 0  # the same for chat messages (default: sent at once)
mail_interval = "60s"  # how often the background sync checks Gmail
chat_interval = "30s"  # and Google Chat
initial_days  = 30     # how far back the quick first sync goes
keep          = "none" # download older mail in the background too: "all", "1y", "6m", "90d" (default: none)
nerd_font     = true   # round avatars (needs a Nerd Font, as most terminal setups have)
older_page    = 10     # how many older threads j at the end of a list loads (+ / - change it there)
read_after    = "1s"   # a mail or chat on the screen this long is read (seen, with WhatsApp's blue ticks): opened or just shown; "0s": only when opened
max_threads   = 150    # at most this many threads on the first sync (older mail: search)
notify        = false  # desktop notifications: new mail and DMs, an agent's send and its cancel button, failed sends (off: none at all; the tmux capsule shows what came)
list_style    = "panel"  # the lists: panel (rows, the picked one a card) or cards (a box each)
images        = "auto" # photos in the screen: auto (kitty graphics, else coloured blocks), kitty, blocks, off
whatsapp_per_hour = 30 # at most this many WhatsApp sends an hour (a linked device that sends a lot risks the account)
ai_command    = ["claude", "-p"]   # what @, S, D and T run
# editor      = "nvim"             # default: $VISUAL, $EDITOR, else the first one installed
# compose     = "editor"           # write mail in the editor instead of the compose screen

# Colours follow varna's desktop theme (~/.local/state/varna/palette.json)
# and change live with it. Set any of them here to override, or include a
# theme file read after this one (its [colors] win).
# [colors]
# accent = "#74c7ec"
# include = "~/.config/narada/theme.toml"

# Sections are the tabs on top. label is a Gmail label id, query a Gmail
# search run on the server, today keeps only threads with mail from today.
[[section]]
name  = "Inbox"
label = "INBOX"

[[section]]
name  = "Today"
label = "INBOX"
today = true

[[section]]
name  = "GitHub"
query = "from:notifications@github.com newer_than:14d"
`
