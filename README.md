<p align="center">
  <img alt="narada" src="assets/logo.svg" width="120">
</p>

<!-- identity -->
<p align="center">
  <b>अश्वत्थः सर्ववृक्षाणां देवर्षीणां च नारदः ।<br>
  गन्धर्वाणां चित्ररथः सिद्धानां कपिलो मुनिः ॥</b><br>
  <i>Among trees I am the sacred fig; among divine sages, Nārada.</i><br>
  <sub>Bhagavad Gītā 10.26</sub>
</p>
<!-- /identity -->

<p align="center">
  <b>Gmail, Google Chat and WhatsApp without leaving the terminal.</b><br>
  Every unread mail and chat in one keyboard-driven screen, and an agent that can read, draft and send them for you.
</p>

<p align="center">
  <a href="https://theyashsawarkar.github.io/narada/try.html"><b>Try it in your browser</b></a>: the screen on made-up mail and chats, no install, nothing sent.
</p>

<p align="center">
  <img alt="narada's Mail place: the places and sections on top, the inbox as rows with coloured avatars on the left, the open thread on the right under a bar in the sender's colour, with its formatting, a table and numbered links" src="assets/screenshots/mail.png" width="100%">
</p>

> *Narada* (नारद) is the divine messenger of Hindu tradition, who carries word
> between the worlds.

Checking mail and Google Chat usually means a browser tab: a context
switch, a mouse, and a page that pulls you into everything else.
**narada** keeps a local copy of both, puts the unread counts in your
tmux status line and opens the full screen with `prefix e`, laid out like
[sangam](https://github.com/Theyashsawarkar/sangam). It runs like lazygit:
type `narada` in any terminal. And because it ships an MCP server, you can
tell Claude "read today's mails" or "mail Priya that Thursday is fine".

## Contents

- [Features](#features)
- [Install](#install)
- [Getting started](#getting-started)
- [The screen](#the-screen)
- [Keys](#keys)
- [WhatsApp](#whatsapp)
- [Claude and other agents](#claude-and-other-agents)
- [Sending safely](#sending-safely)
- [Command line](#command-line)
- [Using it inside tmux](#using-it-inside-tmux)
- [Configuration](#configuration)
- [Files and environment](#files-and-environment)
- [How it works](#how-it-works)
- [Troubleshooting](#troubleshooting)
- [Contributing](#contributing)
- [Roadmap](#roadmap)
- [License](#license)

## Features

- **Mail and chat in one place**: Gmail threads and Google Chat spaces and
  DMs, one key apart (`H` / `L`).
- **Sections, like saved searches**: Inbox, Today, Unread, Starred, or any
  Gmail search (`from:priya newer_than:7d`). Switch with `]]`/`[[`; each tab
  shows its unread count. Search with `/`, keep it as a section with `Space a g`.
- **Opens instantly, works offline**: a background service keeps a local
  copy in sync (Gmail's change feed every minute, chat every 30 seconds),
  so nothing waits on Google. Reading, filtering and local search work
  without a network.
- **Write in your editor**: compose, reply, reply all and forward open
  `$EDITOR` with a header block; save and quit to review, then send.
- **Undo**: archive, trash, read and star are undone with `u`; every send
  waits 10 seconds first, so `u` cancels that too.
- **Claude can use it**: list, search, read, archive and draft mail, read
  and post in chat, through an MCP server and a `--json` CLI. In the screen,
  `A` has Claude write your reply in any chat, WhatsApp chat or mail (you
  use, edit, change or drop its draft), `Ctrl+g` polishes what you typed,
  `Space k k` asks Claude, `Space k s` summarises, `Space k t` gives today's digest.
- **Nothing goes out without you**: an agent's send waits for your `y` in a
  popup (the same idea as [dvarapala](https://github.com/Theyashsawarkar/dvarapala)
  for root commands).
- **Notifications**: new inbox mail and chat DMs or mentions, through
  `notify-send`.
- **WhatsApp too**: link it like WhatsApp Web (scan a QR code) and your
  chats get a third tab, a status-line count and agent tools. See
  [WhatsApp](#whatsapp) for what that means for your account.
- **Several accounts**: work and personal side by side; `Space g a` focuses on one, `Space g A` (or `:signin`) signs in another, or one Google signed out of, without leaving the screen.
- **Safe with your login**: Google's own sign-in in your browser; tokens
  live in the system keyring and are never printed.
- **Vim keys throughout**, no arrows needed.

## Install

**Privacy**: narada runs on your computer and talks only to Google and WhatsApp; there is no narada server. See the [privacy policy](PRIVACY.md) and [terms](TERMS.md).

**Requirements**: Linux, a Google account (Google Chat needs a Google
Workspace account; a personal Gmail gets mail only). Optional: `tmux` for
the popup and status line, `secret-tool` (libsecret) for the keyring,
`notify-send` for notifications, `ffmpeg` for GIFs and video previews on
WhatsApp, `fzf` for the label picker, `wl-copy` or
`xclip` for copying links, [Claude Code](https://docs.claude.com/en/docs/claude-code)
for the AI keys, `pranali` (the small pipe agents use to reach the daemon:
each agent session costs a few MB instead of a whole narada).

With [kosha](https://github.com/Theyashsawarkar/kosha):

```sh
kosha install narada
```

Or with the installer, which downloads the release binary into
`~/.local/share/narada` (or builds it with Go) and links
`~/.local/bin/narada`:

```sh
curl -fsSL https://raw.githubusercontent.com/Theyashsawarkar/narada/main/install.sh | bash
```

Or from source (Go 1.26+):

```sh
git clone https://github.com/Theyashsawarkar/narada && cd narada
make && sudo make install          # or: make install PREFIX=~/.local
```

Arch: `cd packaging/arch && makepkg -si`.

Update by running the installer again; `install.sh --uninstall` removes it.

## Getting started

Try it first on made-up mail, no Google needed:

```sh
narada demo
```

Then just run `narada` (or press `prefix e` in tmux). With no
credentials yet it opens a setup screen in three steps. **1, the OAuth
client**: it asks where your client file is (`Tab` completes the path,
`Enter` on a folder opens it), checks it, and copies it into
`~/.config/narada/client.json`, so the download can be deleted; a pasted
JSON or a typed client ID and secret work too. **2, sign in**: `Enter`
opens Google's sign-in in your browser (`Tab` switches between a work
account and a personal Gmail). **3, the first sync**, with a progress bar,
and then the inbox.

| Key | Setup screen |
|---|---|
| `Tab` | Switch to the next path completion (Enter on a folder opens it) |
| `Enter` | Save the OAuth client file at this path, or start the Google sign-in |
| `Ctrl+t` | Enter the OAuth client ID and secret by hand instead |
| `Ctrl+o` | Open the Google Cloud console credentials page |
| `Ctrl+g` | Show the steps for creating the OAuth client |
| `Ctrl+d` | Start the demo on example mail instead |
| `n` | Rename the account before signing in |
| `c` | Pick a different OAuth client file |
| `y` | Copy the sign-in link |

To use your own mail, narada needs an OAuth client of your own (Google
doesn't hand out one for everyone's terminal tools). This takes about five
minutes, once:

1. Open the [Google Cloud console](https://console.cloud.google.com/), create
   a project (any name), and enable the **Gmail API**, the **Google Chat
   API** and the **People API** (APIs & Services → Library).
2. **OAuth consent screen**: for a Workspace account choose **Internal**
   (no Google review needed; your admin may have to allow it). For a
   personal Gmail choose **External**, add yourself as a test user, then
   **Publish** it, or Google signs you out every 7 days.
3. **Google Chat API → Configuration**: fill in an app name, an avatar URL
   and a description, and turn off "interactive features". Chat's API
   wants this even though narada only acts as you.
4. **Credentials → Create credentials → OAuth client ID → Desktop app**,
   and download the JSON.

Then either run `narada` and follow the setup screen, or do the same from
the command line:

```sh
narada auth setup ~/Downloads/client_secret_*.json
narada auth add work                  # opens Google's sign-in page
narada auth add personal --no-chat    # a personal Gmail: mail only
# a personal Gmail on its own (External) Cloud project, when work's client is Internal:
narada auth setup ~/Downloads/personal_client.json --account personal
narada service install                # background sync, notifications, agents' socket
claude mcp add --scope user narada -- narada mcp
narada doctor                         # checks all of it
```

`narada` opens the screen.

## The screen

<p align="center">
  <img alt="A Google Chat conversation: each person's messages under their name with a bar in their colour, yours indented with a mauve bar, a quoted reply and a reaction" src="assets/screenshots/chat.png" width="49%">
  <img alt="The WhatsApp place: the places on top, the sections in a strip under them, the chat list with the picked chat marked by a green bar, and a conversation with a photo and read ticks" src="assets/screenshots/whatsapp.png" width="49%">
</p>
<p align="center"><sub>All screenshots use <code>narada demo</code>: made-up mail, chats and people.</sub></p>

On top, the **places**: Mail (blue), Chat (teal), WhatsApp (green) and the
AI requests (peach), each with its count, and you on the right, by name
(your WhatsApp name, your Google name, else the address or number). Under
them the place's **sections** in one strip (Inbox, Unread, Sent… or All,
Unread, People, Groups, Scheduled, Archived, Status), counts coloured by
what they count. Then the list on the left, what's open on the right, and
the mode and the keys that matter now at the bottom. Below 100 columns the
list and what's open take turns: Enter opens, `h` or Esc goes back.

Places are `H` / `L` (or `gt` / `gT`, `2gt` for Chat, `Space t m/c/w/a`), sections
`Tab` / `Shift+Tab` (or `]]` / `[[`), as tabs are anywhere. **The mouse works too**: click a place, a
section, a row (click it again to open it) or a message (to pick it), and the
wheel scrolls what's under it. Opening a chat lets you read and write it
(`i`); `j` / `k` pick a message for `r`, `e`, `yy` and the rest, and a key for
one message with none picked acts on the latest. Esc goes back one step:
picking → reading → the list. What you were writing stays, for each chat,
until you send it or clear it (`Ctrl+u`).

Colour always means something, and always comes with a shape or a word:
each person has their own colour (avatar, name, the bar by their messages),
yours is mauve, mentions are pink with an `@`, files yellow with 📎, links
sky blue and underlined, unread bold with a dot or a count, "new" red. All
of it follows varna's theme (`~/.local/state/varna/palette.json`), every
colour of it, and recolours live when the theme changes.

- **Mail list**: rows on one panel, divided by hairlines: who and when, the
  subject, the start of the last message, chips for the message count and
  labels. Unread has a `●`, the picked row a bar in the place's colour.
- **Thread**: the subject on top, then each message under its sender, the
  body beside a bar in the sender's colour. HTML mail is turned into
  terminal formatting: headings, bold and italics, lists, real tables (long
  cells wrap inside the grid), buttons, and numbered links (`gx` and a
  number opens one). Layout tables and hidden preview text are dropped; `b`
  opens the thread in Gmail for the sender's full layout. Older messages
  fold to one line (`za` opens them all), quoted replies fold away (`zq`).
- **Chat and WhatsApp**: messages grouped by sender under their name and
  time, each beside a bar in their colour; yours indented with a mauve bar
  and your ticks. Google Chat's formatting shows as sent: bullets, bold,
  italics, strikes, `code`, quotes. Nothing is ever drawn to the right of a
  message, so text a terminal measures differently (Hindi, Marathi) can't
  push a frame out of line (see Troubleshooting). A long message shows its first
  lines and its attachments, with "⋯ N more lines": `za` opens or folds
  the picked one, `zR` / `zM` every one.
- **AI requests** (`Space t a`): every send an agent is waiting on, mail, Chat and
  WhatsApp in one list, each on a card showing exactly what would go out.
  Only `y` (send), `e` (edit first) and `n` (decline, pressed twice) answer
  one; no other key can send an agent's message.

## Keys

narada works like Vim, with the key grammar every Vayu tool shares
([ADR 9](docs/adr/0009-the-shared-space-grammar.md)). **NORMAL** mode moves
and acts with Vim's own keys: `j`/`k` (`5j` moves five), `gg`/`G` (`5G` the
fifth), `H`/`L` the places, `]]`/`[[` the sections, `Ctrl+d`/`Ctrl+u` half a
page, `Ctrl+j`/`Ctrl+k` scroll what's open (`scroll_lines`), `n`/`N` the next
unread, `i` writes (**INSERT**, `Esc` back), `r` replies, `e` archives (`u`
undoes it), `dd` deletes (it asks first, and only `y` says yes), `v` picks a
range (**VISUAL**), `:` runs a command. **Space is the leader**: everything
else lives under it in groups whose letters mean the same in every Vayu tool
(`t` tabs, `y` copy, `f` find, `r` refresh, `a` add, `d` delete, `e` edit,
`o` open, `g` go to, `m` mark, `k` ask the AI), plus narada's own (`c` this
chat, `i` this message, `w` window, `x` the AI requests). Press Space and
wait, and a menu shows what can follow (typed straight on, it never shows);
`Backspace` goes up a level, `Esc` cancels. `Space Space` searches every
action, `/` finds anything (an action, a chat, a person, a message or a
mail), and `?` lists every key. A key that moved says where it went (`:news`
lists them all, as the screen does once after an update).

**What you see is seen.** A mail, a Google Chat space or a WhatsApp chat
you go to (opened, or just moved to in the list) and that stays on the
right for a moment (`read_after`, a second) is marked read: Gmail's unread
goes, Chat's read state moves, and WhatsApp sends its blue ticks. A reply
that comes in while the chat is on the screen is seen the same way, once it
has been drawn a moment, without having to answer it. Only what was drawn
is marked: a message that arrives just after stays unread until it, too,
has been on the screen a moment, and a chat scrolled up away from its
newest messages isn't seen until you're at its end. Moving on within that
moment marks nothing; so does what only came under the cursor because the
list moved (starting up, or the Unread section, which keeps what you read
there on its list until you leave it, so the next one doesn't slide under
the cursor). Nothing is marked under a popup (search, `:`, the palette…),
while the terminal has no focus, or in a tmux window or pane you aren't
on. WhatsApp statuses are never shown as seen to the people who posted
them.

A Google Chat space marked read or unread (seen, `~`, `Space m r` / `m u`,
several picked with `v`, `Space m R`, or by an agent) changes here at once
and in Chat's own read state, which the phone and the web show. When Chat
can't be reached just then (the network down, Chat having a bad moment),
the read state waits and goes with the next sync; until it has, a sync
keeps what you did here instead of Chat's older read state.

**Mail waiting for Gmail.** A change (read, archive, star, a label, trash)
shows at once and goes to Gmail behind it. When Gmail is busy the toast
turns yellow ("archived · Gmail is busy, it goes by itself") and the
line of sections says what waits, on its right: `◷ 3 changes on their way`, `catching up ▰▰▱▱ 1,064
to go` while a sync downloads what changed (newest first), and when Gmail
asked narada to slow down, until when. A change Gmail refused for good is
put back as it was and shows in red (`! Gmail refused 1 change · :queue`).
`:queue` lists every change waiting or refused: `R` sends one now (or a
refused one again), `x` cancels it. A send that failed for a passing
reason shows in Sent as `◷ not sent yet · again 13:40` and goes by itself;
`R` tries it now.

**The command bar** (`:`) floats in the middle: type a few letters and the
rest of the best match shows in grey (`→` takes it), with up to eight
suggestions and their keys; `Tab` picks, `Enter` runs. Arguments complete
too (`:label`, `:account`, `:signin`, `:go`, `:chat`, `:later`, `:react`, `:mute`,
`:set`, `:map`, `:help`); every action is a command by its name
(`:go.inbox`), a count goes in front (`:3archive`) and from VISUAL the range
(`:'<,'>read`). `↑` walks the history (kept across runs), `Ctrl+r` searches
it. `:set scroll_lines=5`, `:set compact` and `:map gh go.inbox` last the
session; `[keys.normal]` in config.toml keeps your own keys.

**Vim's verbs** work on threads and chats: `dj`, `d3j`, `dG` trash what they
span after one question; `.` repeats the last change; `u` / `Ctrl+r` undo and
redo (a send is only ever taken back inside its undo window); `gv` picks the
last range again; `ma` sets a mark and `'a` comes back to it, even after a
restart; `Ctrl+o` / `]j` walk the jump list; `Space f h` with something open
searches inside it, then `n` / `N`; `*` / `#` step through one sender's
messages; `Space u` toggles the layout (`u f` what's open full width, `u p`
no preview, `u c` a compact list, `u i` pictures).

**The message box speaks Vim too.** `Esc` while writing goes to the box's
own NORMAL, keeping your text and cursor: `h l w b e 0 $`, `j k gg G`, `x dw dd
D cw ciw C`, `u` / `Ctrl+r`, `p`, then `i a I A o` to type again; `Enter`
still sends, and a second `Esc` leaves the box with your text kept. `Space e e`
there (or `Ctrl+x Ctrl+e` while typing) edits the message in `$EDITOR`. The
compose screen works the same way (`Ctrl+s` sends the mail), in every field.

<p align="center">
  <img alt="Space pressed in the WhatsApp place: a menu along the bottom lists what each next key does, grouped in four columns, with the mode LEADER in the bar" src="assets/screenshots/leader.png" width="80%">
</p>

<!-- keys: generated from the keymap; run the tests with -update -->
**Everywhere**

| Keys | What it does |
|---|---|
| <kbd>j</kbd> or <kbd>Down</kbd> | Move to the next thread, chat or (picking) message (5j: five) |
| <kbd>k</kbd> or <kbd>Up</kbd> | Move to the previous thread, chat or (picking) message |
| <kbd>h</kbd> | Move to the list |
| <kbd>l</kbd> | Move to what's open |
| <kbd>g</kbd> <kbd>g</kbd> or <kbd>Home</kbd> | Jump to the first thread, chat or message (5gg: the fifth) |
| <kbd>G</kbd> or <kbd>End</kbd> | Jump to the last thread, chat or message (5G: the fifth) |
| <kbd>L</kbd> | Go to the next place (Mail, Chat, WhatsApp, the AI requests) |
| <kbd>H</kbd> | Go to the previous place |
| <kbd>g</kbd> <kbd>t</kbd> | Go to the next place (2gt: Chat; 1 Mail, 3 WhatsApp, 4 the AI requests) |
| <kbd>g</kbd> <kbd>T</kbd> | Go to the previous place |
| <kbd>]</kbd> <kbd>]</kbd> or <kbd>Tab</kbd> | Switch to the next section (Unread, Groups, Sent…) |
| <kbd>[</kbd> <kbd>[</kbd> or <kbd>Shift+Tab</kbd> | Switch to the previous section |
| <kbd>Ctrl+n</kbd> | Switch to the next chat, staying in the conversation |
| <kbd>Ctrl+p</kbd> | Switch to the previous chat, staying in the conversation |
| <kbd>J</kbd> | Move to the next message in what's open (mail: the next thread) |
| <kbd>K</kbd> | Move to the previous message in what's open (mail: the previous thread) |
| <kbd>n</kbd> | Jump to the next unread thread or chat |
| <kbd>N</kbd> | Jump to the previous unread thread or chat |
| <kbd>Ctrl+d</kbd> | Scroll what's open half a page down |
| <kbd>Ctrl+u</kbd> | Scroll what's open half a page up |
| <kbd>Ctrl+f</kbd> or <kbd>PgDn</kbd> | Scroll what's open a page down |
| <kbd>Ctrl+b</kbd> or <kbd>PgUp</kbd> | Scroll what's open a page up |
| <kbd>Ctrl+j</kbd> | Scroll what's open 3 lines down (scroll_lines sets how many) |
| <kbd>Ctrl+k</kbd> | Scroll what's open 3 lines up |
| <kbd>Ctrl+e</kbd> | Scroll what's open a line down |
| <kbd>Ctrl+y</kbd> | Scroll what's open a line up |
| <kbd>Enter</kbd> | Open the thread or chat (picking: a photo full size, a reply's original) |
| <kbd>q</kbd> | Go back a step (q at the top quits) |
| <kbd>Esc</kbd> | Go back a step: close what's open, clear the picks, the filter, the search |
| <kbd>/</kbd> or <kbd>Space</kbd> <kbd>f</kbd> <kbd>f</kbd> | Search everything: actions, chats, people, messages and mail (Gmail's search words work) |
| <kbd>?</kbd> or <kbd>Space</kbd> <kbd>?</kbd> | Show every key |
| <kbd>:</kbd> | Run a command: archive, trash, read, star, label, mute, account, sync, q (Tab completes) |
| <kbd>i</kbd> | Start writing: a message in a chat, a reply in mail |
| <kbd>a</kbd> | Start writing: a message in a chat, a reply to everyone in mail |
| <kbd>g</kbd> <kbd>i</kbd> | Go back into the message box, to what you were writing |
| <kbd>r</kbd> | Send a reply (in chat: to the picked message, quoting it) |
| <kbd>R</kbd> | Send a reply to everyone on the thread (WhatsApp group: privately; a failed send: again) |
| <kbd>o</kbd> | Create a new mail, or a message in this chat |
| <kbd>O</kbd> | Start a conversation with someone |
| <kbd>d</kbd> <kbd>d</kbd> or <kbd>Space</kbd> <kbd>d</kbd> <kbd>d</kbd> | Trash the thread, or delete the picked message (asks first) |
| <kbd>e</kbd> or <kbd>Space</kbd> <kbd>m</kbd> <kbd>a</kbd> | Move the thread or WhatsApp chat out of the inbox (archive; u undoes it) |
| <kbd>y</kbd> <kbd>y</kbd> or <kbd>Space</kbd> <kbd>y</kbd> <kbd>y</kbd> | Copy the picked message (else the link to what's open) |
| <kbd>~</kbd> | Toggle read / unread (or everything picked) |
| <kbd>u</kbd> | Undo the last change, or cancel a send in its undo window |
| <kbd>Ctrl+r</kbd> | Run what u undid again (redo; a send is never redone) |
| <kbd>.</kbd> | Run the last change again on the item you're on (repeat: j. does it to the next) |
| <kbd>x</kbd> | Trash the thread, or delete the picked message (asks first, like dd) |
| <kbd>g</kbd> <kbd>v</kbd> | Pick the last range again (VISUAL) |
| <kbd>Ctrl+o</kbd> or <kbd>[</kbd> <kbd>j</kbd> | Jump back to where you were before (the jump list: opens, gg, G, marks) |
| <kbd>]</kbd> <kbd>j</kbd> | Jump forward again in the jump list |
| <kbd>*</kbd> | Jump to the next message from the picked message's sender (in a chat) |
| <kbd>#</kbd> | Jump to the previous message from the picked message's sender (in a chat) |
| <kbd>v</kbd> | Pick several (VISUAL): j/k, gg, G grow it, then d, e, ~ or y act on all |
| <kbd>V</kbd> | Pick the whole list (again clears) |
| <kbd>g</kbd> <kbd>f</kbd> or <kbd>Space</kbd> <kbd>o</kbd> <kbd>f</kbd> | Open the attachments (kept in ~/Downloads/narada) |
| <kbd>g</kbd> <kbd>F</kbd> or <kbd>Space</kbd> <kbd>y</kbd> <kbd>f</kbd> | Save the attachments (in ~/Downloads/narada) |
| <kbd>g</kbd> <kbd>x</kbd> or <kbd>Space</kbd> <kbd>o</kbd> <kbd>l</kbd> | Open a link from what's open, by its number |
| <kbd>A</kbd> or <kbd>Space</kbd> <kbd>k</kbd> <kbd>d</kbd> | Send this chat or mail to Claude to write your reply (you use, edit, change or drop its draft) |
| <kbd>m</kbd> <kbd>a-z</kbd> | Set a mark (a to z) on this thread or chat; it lasts across runs |
| <kbd>'</kbd> <kbd>a-z</kbd> | Jump to the mark (a to z), wherever it is |
| <kbd>Space</kbd> <kbd>Space</kbd> | Search every action and run one (the palette) |
| <kbd>Space</kbd> <kbd>a</kbd> | *Add…* |
| <kbd>Space</kbd> <kbd>a</kbd> <kbd>n</kbd> | Create a new mail, or a message in this chat |
| <kbd>Space</kbd> <kbd>a</kbd> <kbd>c</kbd> | Start a conversation with someone |
| <kbd>Space</kbd> <kbd>e</kbd> | *Edit…* |
| <kbd>Space</kbd> <kbd>e</kbd> <kbd>t</kbd> | Set another time for a scheduled send (in Scheduled) |
| <kbd>Space</kbd> <kbd>f</kbd> | *Find…* |
| <kbd>Space</kbd> <kbd>f</kbd> <kbd>h</kbd> | Search inside what's open (then n / N step through the matches); in the list: only this section |
| <kbd>Space</kbd> <kbd>f</kbd> <kbd>u</kbd> or <kbd>Space</kbd> <kbd>g</kbd> <kbd>u</kbd> | Show only the unread (the Unread section) |
| <kbd>Space</kbd> <kbd>g</kbd> | *Go to…* |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>i</kbd> | Go to the Inbox section |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>S</kbd> | Go to the Sent section |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>l</kbd> | Go to the Scheduled section |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>a</kbd> | Switch account (all, then each) |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>A</kbd> | Add a Google account (sign in with your browser) |
| <kbd>Space</kbd> <kbd>i</kbd> | *This message…* |
| <kbd>Space</kbd> <kbd>i</kbd> <kbd>f</kbd> | Send the thread or the picked WhatsApp message on to someone (forward) |
| <kbd>Space</kbd> <kbd>i</kbd> <kbd>R</kbd> | Send a failed mail or message again |
| <kbd>Space</kbd> <kbd>k</kbd> | *Ask the AI…* |
| <kbd>Space</kbd> <kbd>k</kbd> <kbd>k</kbd> | Open a question to Claude, with this thread or chat as context |
| <kbd>Space</kbd> <kbd>k</kbd> <kbd>s</kbd> | Show Claude's summary of the thread or the chat's recent messages |
| <kbd>Space</kbd> <kbd>k</kbd> <kbd>t</kbd> | Show today's digest: what came in and what needs you |
| <kbd>Space</kbd> <kbd>m</kbd> | *Mark…* |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>s</kbd> | Toggle the star on the thread or picked message |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>r</kbd> | Set it as read (or everything picked) |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>u</kbd> | Set it as unread (or everything picked) |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>R</kbd> | Set everything in this list as read |
| <kbd>Space</kbd> <kbd>o</kbd> | *Open…* |
| <kbd>Space</kbd> <kbd>o</kbd> <kbd>b</kbd> | Open the thread or chat in the browser |
| <kbd>Space</kbd> <kbd>q</kbd> | Quit narada |
| <kbd>Space</kbd> <kbd>r</kbd> | *Refresh…* |
| <kbd>Space</kbd> <kbd>r</kbd> <kbd>r</kbd> | Reload mail and chat from Google now (sync) |
| <kbd>Space</kbd> <kbd>t</kbd> | *Tabs…* |
| <kbd>Space</kbd> <kbd>t</kbd> <kbd>m</kbd> | Go to Mail |
| <kbd>Space</kbd> <kbd>t</kbd> <kbd>c</kbd> | Go to Google Chat |
| <kbd>Space</kbd> <kbd>t</kbd> <kbd>w</kbd> | Go to WhatsApp |
| <kbd>Space</kbd> <kbd>t</kbd> <kbd>a</kbd> | Go to the AI requests |
| <kbd>Space</kbd> <kbd>u</kbd> | *Toggles…* |
| <kbd>Space</kbd> <kbd>u</kbd> <kbd>f</kbd> | Toggle what's open across the whole width (zoom) |
| <kbd>Space</kbd> <kbd>u</kbd> <kbd>p</kbd> | Toggle the preview pane beside the list |
| <kbd>Space</kbd> <kbd>u</kbd> <kbd>c</kbd> | Toggle a compact list (no blank rows around each row) |
| <kbd>Space</kbd> <kbd>u</kbd> <kbd>i</kbd> | Toggle pictures inline in what's open |
| <kbd>Space</kbd> <kbd>w</kbd> | *Window…* |
| <kbd>Space</kbd> <kbd>w</kbd> <kbd>h</kbd> | Move to the list |
| <kbd>Space</kbd> <kbd>w</kbd> <kbd>l</kbd> | Move to what's open |
| <kbd>Space</kbd> <kbd>w</kbd> <kbd>w</kbd> | Move to the other pane |
| <kbd>Space</kbd> <kbd>x</kbd> | *AI requests…* |
| <kbd>Space</kbd> <kbd>x</kbd> <kbd>x</kbd> | Go to the AI requests (y sends, e edits, n n declines) |
| <kbd>Space</kbd> <kbd>y</kbd> | *Copy…* |
| <kbd>Space</kbd> <kbd>y</kbd> <kbd>l</kbd> | Copy the link to the thread or chat |

**In Mail**

| Keys | What it does |
|---|---|
| <kbd>d</kbd> <kbd>j</kbd> | Trash this thread and the next ones (3dj or d3j: three more; asks first) |
| <kbd>d</kbd> <kbd>k</kbd> | Trash this thread and the ones above (asks first) |
| <kbd>d</kbd> <kbd>G</kbd> | Trash every thread from here to the end of the list (asks first) |
| <kbd>d</kbd> <kbd>g</kbd> <kbd>g</kbd> | Trash every thread from the top of the list to here (asks first) |
| <kbd>z</kbd> <kbd>a</kbd> or <kbd>Space</kbd> <kbd>u</kbd> <kbd>z</kbd> | Toggle every message in the thread open / folded |
| <kbd>z</kbd> <kbd>M</kbd> | Toggle every message in the thread folded |
| <kbd>z</kbd> <kbd>R</kbd> | Toggle every message in the thread open |
| <kbd>z</kbd> <kbd>o</kbd> | Open the folded messages of the thread (mail has no picked message: all of them) |
| <kbd>z</kbd> <kbd>c</kbd> | Close the messages of the thread to one line each (all of them) |
| <kbd>z</kbd> <kbd>q</kbd> or <kbd>Space</kbd> <kbd>u</kbd> <kbd>q</kbd> | Toggle the quoted text in the thread |
| <kbd>Space</kbd> <kbd>a</kbd> | *Add…* |
| <kbd>Space</kbd> <kbd>a</kbd> <kbd>g</kbd> | Save the current search as a section |
| <kbd>Space</kbd> <kbd>d</kbd> | *Delete…* |
| <kbd>Space</kbd> <kbd>d</kbd> <kbd>s</kbd> | Remove the current saved-search section (asks first) |
| <kbd>Space</kbd> <kbd>g</kbd> | *Go to…* |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>s</kbd> | Go to the Starred section |
| <kbd>Space</kbd> <kbd>m</kbd> | *Mark…* |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>l</kbd> | Toggle a label on the thread (add or remove one) |
| <kbd>Space</kbd> <kbd>r</kbd> | *Refresh…* |
| <kbd>Space</kbd> <kbd>r</kbd> <kbd>o</kbd> | Update the list with older mail |
| <kbd>Space</kbd> <kbd>r</kbd> <kbd>+</kbd> | Update how many older mails load at a time: more (10, 25, 50, 100) |
| <kbd>Space</kbd> <kbd>r</kbd> <kbd>-</kbd> | Update how many older mails load at a time: fewer |

**On WhatsApp**

| Keys | What it does |
|---|---|
| <kbd>Space</kbd> <kbd>,</kbd> | *Settings…* |
| <kbd>Space</kbd> <kbd>,</kbd> <kbd>l</kbd> | Connect this machine to WhatsApp with a QR code (link) |
| <kbd>Space</kbd> <kbd>,</kbd> <kbd>L</kbd> | Connect this machine to WhatsApp with your phone number and a code (link) |
| <kbd>Space</kbd> <kbd>c</kbd> | *This chat…* |
| <kbd>Space</kbd> <kbd>c</kbd> <kbd>i</kbd> | Show the group's people, admins and description |
| <kbd>Space</kbd> <kbd>c</kbd> <kbd>v</kbd> | Set your vote in the picked WhatsApp poll |
| <kbd>Space</kbd> <kbd>e</kbd> | *Edit…* |
| <kbd>Space</kbd> <kbd>e</kbd> <kbd>d</kbd> | Set the chat's messages to disappear after 24 hours (again: 7 days, 90 days, off) |
| <kbd>Space</kbd> <kbd>g</kbd> | *Go to…* |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>t</kbd> | Go to the WhatsApp statuses |
| <kbd>Space</kbd> <kbd>g</kbd> <kbd>r</kbd> | Go to the archived WhatsApp chats |
| <kbd>Space</kbd> <kbd>i</kbd> | *This message…* |
| <kbd>Space</kbd> <kbd>i</kbd> <kbd>p</kbd> | Send a private reply to the picked WhatsApp group message |
| <kbd>Space</kbd> <kbd>m</kbd> | *Mark…* |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>z</kbd> | Set the chat muted for 8 hours (again: a week, then always, then unmuted) |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>b</kbd> | Set the person in this chat as blocked (asks first; again unblocks) |

**Picking several (VISUAL)**

| Keys | What it does |
|---|---|
| <kbd>j</kbd> or <kbd>k</kbd> or <kbd>gg</kbd> or <kbd>G</kbd> | Grow the range down / up / to the top / to the end |
| <kbd>d</kbd> | Move everything picked to the trash (asks first) |
| <kbd>e</kbd> | Move everything picked out of the inbox (archive; u undoes it) |
| <kbd>~</kbd> | Toggle everything picked read / unread |
| <kbd>y</kbd> | Copy the subjects or chat names picked |
| <kbd>Esc</kbd> or <kbd>v</kbd> | Leave VISUAL (nothing stays picked) |

**Writing a message (INSERT)**

| Keys | What it does |
|---|---|
| | *While typing* |
| <kbd>Esc</kbd> | Switch to the box's own NORMAL (the text and the cursor stay; Esc again leaves the box) |
| <kbd>Ctrl+x</kbd> <kbd>Ctrl+e</kbd> | Edit the message in your editor ($EDITOR), then come back |
| <kbd>Enter</kbd> | Send the message and keep writing the next one |
| <kbd>Alt+Enter</kbd> or <kbd>Ctrl+j</kbd> | Start a new line in the message |
| <kbd>Ctrl+o</kbd> | Add a file to the message |
| <kbd>Ctrl+v</kbd> | Paste a copied image (a screenshot) into the message |
| <kbd>Ctrl+t</kbd> | Send the message later (tomorrow 9am, fri 6pm, in 2h) |
| <kbd>Ctrl+g</kbd> | Edit what you typed with Claude: polish it (your words, fixed up) |
| <kbd>Ctrl+r</kbd> | Record a voice note on WhatsApp (again stops and adds it; Enter sends it, Esc drops it) |
| <kbd>Ctrl+p</kbd> | Send what you wrote as a WhatsApp poll: the question, then one option per line |
| <kbd>@</kbd> | Pick someone to tag on WhatsApp from the list (Up/Down, Enter or Tab; Esc for none) |
| <kbd>Left</kbd> or <kbd>Right</kbd> or <kbd>Alt+b</kbd> or <kbd>Alt+f</kbd> or <kbd>Ctrl+a</kbd> or <kbd>Ctrl+e</kbd> | Move the cursor by letter, word, line start / end |
| <kbd>Ctrl+w</kbd> or <kbd>Ctrl+k</kbd> or <kbd>Ctrl+u</kbd> | Delete the word before the cursor / to the end / the whole message |

**The message box's NORMAL (Esc while writing)**

| Keys | What it does |
|---|---|
| <kbd>h</kbd> or <kbd>l</kbd> or <kbd>w</kbd> or <kbd>b</kbd> or <kbd>e</kbd> or <kbd>0</kbd> or <kbd>^</kbd> or <kbd>$</kbd> | Move the cursor in the message by a letter, a word, to the line's start / end |
| <kbd>j</kbd> or <kbd>k</kbd> or <kbd>gg</kbd> or <kbd>G</kbd> | Move the cursor a line down / up, to the first / last line |
| <kbd>x</kbd> or <kbd>dw</kbd> or <kbd>dd</kbd> or <kbd>D</kbd> | Delete a letter / a word / the line / to the end of the line |
| <kbd>cw</kbd> or <kbd>ciw</kbd> or <kbd>C</kbd> | Delete a word / the word under the cursor / the rest of the line and type in its place (cw, ciw, C) |
| <kbd>u</kbd> or <kbd>Ctrl+r</kbd> | Undo / redo a change to the message |
| <kbd>i</kbd> or <kbd>a</kbd> or <kbd>I</kbd> or <kbd>A</kbd> or <kbd>o</kbd> | Start typing again: here, after, at the line's start / end, on a new line |
| <kbd>p</kbd> | Paste the copied text after the cursor |
| <kbd>Enter</kbd> | Send the message from the box's NORMAL (the compose screen: Ctrl+s) |
| <kbd>Esc</kbd> or <kbd>q</kbd> | Leave the box (what you wrote stays for this chat) |
| <kbd>Space</kbd> <kbd>e</kbd> | *Edit…* |
| <kbd>Space</kbd> <kbd>e</kbd> <kbd>e</kbd> | Edit the message in your editor ($EDITOR) from the box's NORMAL |

**Claude writing your reply**

| Keys | What it does |
|---|---|
| <kbd>1</kbd> <kbd>-</kbd> <kbd>4</kbd> | Pick one of the four suggested asks for Claude (reply, say yes, say no, …) |
| <kbd>Tab</kbd> | Toggle more context for Claude (older messages, or your sent mail for tone) |
| <kbd>y</kbd> | Send Claude's draft as yours (through the undo window) |
| <kbd>e</kbd> | Edit Claude's draft yourself before sending |
| <kbd>c</kbd> | Request changes to Claude's draft (shorter, warmer, in Hindi, or your own words) |
| <kbd>Left</kbd> or <kbd>Right</kbd> | Show the previous / next version of the draft |
| <kbd>n</kbd> or <kbd>Esc</kbd> | Cancel Claude's draft (nothing is sent) |

**Writing a mail**

| Keys | What it does |
|---|---|
| <kbd>i</kbd> or <kbd>a</kbd> or <kbd>I</kbd> or <kbd>A</kbd> or <kbd>Enter</kbd> | Start typing again in the field you're on (after Esc made it read-only) |
| <kbd>j</kbd> or <kbd>k</kbd> | Move to the next / previous field while read-only (in the body: a line down / up) |
| <kbd>Esc</kbd> or <kbd>q</kbd> | Close the mail while read-only (asks first once something is written) |
| | *While typing* |
| <kbd>Tab</kbd> or <kbd>Shift+Tab</kbd> | Move to the next / previous field (Tab adds what you typed first) |
| <kbd>Esc</kbd> | Stop typing: back to read-only (the text and the cursor stay) |
| <kbd>Up</kbd> or <kbd>Down</kbd> | Pick a contact from the suggestions |
| <kbd>Enter</kbd> or <kbd>,</kbd> | Add the picked contact or typed address, and stay for more |
| <kbd>Backspace</kbd> | Take the last recipient off (in an empty To, Cc or Bcc) |
| <kbd>Ctrl+s</kbd> | Send the mail (after the undo window) |
| <kbd>Ctrl+t</kbd> | Send the mail later (pick or type when: tomorrow 9am, fri 6pm, in 2h) |
| <kbd>Ctrl+d</kbd> | Save the mail as a Gmail draft and close it |
| <kbd>Ctrl+o</kbd> | Add files to the mail (x takes one off in Files) |
| <kbd>Ctrl+e</kbd> | Edit the whole mail in your editor, then come back |
| <kbd>Ctrl+q</kbd> | Toggle the quoted text under a reply or forward |
| <kbd>Left</kbd> or <kbd>Right</kbd> | Select a recipient pill (in an empty To, Cc or Bcc; Backspace takes it off) |
| <kbd>Ctrl+b</kbd> | Toggle the Cc and Bcc fields |
| <kbd>Ctrl+g</kbd> | Toggle your Gmail signature under the mail |
| <kbd>Ctrl+f</kbd> | Switch the account the mail is sent from |
| <kbd>PgUp</kbd> or <kbd>PgDn</kbd> | Scroll the message you're replying to |

**Searching (/)**

| Keys | What it does |
|---|---|
| | *While typing* |
| <kbd>Up</kbd> or <kbd>Down</kbd> | Move between the results (Ctrl+p / Ctrl+n too) |
| <kbd>Enter</kbd> | Open the result, or do the action |
| <kbd>Tab</kbd> | Switch where it looks: here, or everywhere |
| <kbd>Ctrl+u</kbd> | Clear the search |
| <kbd>Esc</kbd> | Close the search |

**Reviewing what you wrote**

| Keys | What it does |
|---|---|
| <kbd>y</kbd> | Send the message you wrote (after the undo window) |
| <kbd>t</kbd> | Send the message later (pick or type when) |
| <kbd>e</kbd> | Edit the message again in your editor |
| <kbd>+</kbd> | Add a file to the message |
| <kbd>-</kbd> | Take the last file off the message (+ adds it back) |
| <kbd>d</kbd> | Save the message as a Gmail draft instead of sending |
| <kbd>n</kbd> | Delete the message you wrote (discard; n twice, so a stray n keeps it) |

**An agent's message waiting**

| Keys | What it does |
|---|---|
| <kbd>y</kbd> | Send the message an agent wrote (after the undo window) |
| <kbd>e</kbd> | Edit the agent's message in your editor first |
| <kbd>u</kbd> | Undo your edit of the agent's message |
| <kbd>d</kbd> | Toggle the changes marked in your edit of the agent's message |
| <kbd>s</kbd> | Move to the next message waiting (leaves this one waiting) |
| <kbd>J</kbd> or <kbd>K</kbd> | Scroll the details of the agent's message |
| <kbd>n</kbd> | Cancel the agent's message (decline; nothing is sent) |
| <kbd>q</kbd> | Leave the agent's message waiting and go back |

**Mail waiting for Gmail (:queue)**

| Keys | What it does |
|---|---|
| <kbd>j</kbd> or <kbd>k</kbd> | Pick the next or previous change waiting for Gmail |
| <kbd>R</kbd> | Send the picked mail change to Gmail now (a refused one: try again) |
| <kbd>x</kbd> | Cancel the picked mail change (y confirms; put back as it was) |
| <kbd>q</kbd> | Close the list of mail waiting for Gmail |

**First start**

| Keys | What it does |
|---|---|
| <kbd>n</kbd> | Rename the account before signing in |
| <kbd>c</kbd> | Pick a different OAuth client file |
| <kbd>y</kbd> | Copy the sign-in link |
| | *While typing* |
| <kbd>Tab</kbd> | Switch to the next path completion (Enter on a folder opens it) |
| <kbd>Enter</kbd> | Save the OAuth client file at this path, or start the Google sign-in |
| <kbd>Ctrl+t</kbd> | Enter the OAuth client ID and secret by hand instead |
| <kbd>Ctrl+o</kbd> | Open the Google Cloud console credentials page |
| <kbd>Ctrl+g</kbd> | Show the steps for creating the OAuth client |
| <kbd>Ctrl+d</kbd> | Start the demo on example mail instead |

**In Google Chat and On WhatsApp**

| Keys | What it does |
|---|---|
| <kbd>z</kbd> <kbd>z</kbd> | Scroll the picked message to the middle |
| <kbd>z</kbd> <kbd>t</kbd> | Scroll the picked message to the top |
| <kbd>z</kbd> <kbd>b</kbd> | Scroll the picked message to the bottom |
| <kbd>g</kbd> <kbd>d</kbd> or <kbd>%</kbd> | Jump to the message the picked reply quotes |
| <kbd>Backspace</kbd> | Jump back to the reply you came from (after gd) |
| <kbd>p</kbd> | Paste the clipboard into the message box (text, or a picture as a file) |
| <kbd>z</kbd> <kbd>a</kbd> or <kbd>Space</kbd> <kbd>u</kbd> <kbd>z</kbd> | Toggle the picked long message open / folded (none picked: every one) |
| <kbd>z</kbd> <kbd>o</kbd> | Open the picked long message in full |
| <kbd>z</kbd> <kbd>c</kbd> | Close the picked long message to its first lines |
| <kbd>z</kbd> <kbd>R</kbd> | Open every long message in the chat |
| <kbd>z</kbd> <kbd>M</kbd> | Close every long message in the chat to its first lines |
| <kbd>Space</kbd> <kbd>a</kbd> | *Add…* |
| <kbd>Space</kbd> <kbd>a</kbd> <kbd>f</kbd> | Send a file into this chat |
| <kbd>Space</kbd> <kbd>e</kbd> | *Edit…* |
| <kbd>Space</kbd> <kbd>e</kbd> <kbd>e</kbd> | Edit your picked message (WhatsApp: within 15 minutes) |
| <kbd>Space</kbd> <kbd>e</kbd> <kbd>r</kbd> | Rename the chat (spaces and groups for everyone) |
| <kbd>Space</kbd> <kbd>i</kbd> | *This message…* |
| <kbd>Space</kbd> <kbd>i</kbd> <kbd>e</kbd> | Toggle a reaction on the picked message, or send one to a status |
| <kbd>Space</kbd> <kbd>m</kbd> | *Mark…* |
| <kbd>Space</kbd> <kbd>m</kbd> <kbd>p</kbd> | Toggle the chat pinned on top (WhatsApp: on your phone too; picking: the message) |
<!-- /keys -->

**Keys** (`?`): a window in the middle of the screen with every key,
grouped, and a filter: type `send` and only the keys that send stay.

**Picking files** (`Ctrl+o` in a mail, `+` when reviewing, `Space a f` in chat): a
window listing the files under the folder you're in (`Ctrl+r` switches to
home or Downloads, `Ctrl+h` shows hidden ones). Type to narrow it down; the
right side previews the highlighted file: text with line numbers, an
image's size (the picture itself with `chafa` installed), a PDF's first
page (with `pdftotext`). `Tab` picks several, `Enter` adds them.

**The conversation** is bubbles: their messages under their name and time,
each in a rounded bubble on the left; yours on the right in the accent
colour, with your ticks (blue once read), with a blank line between one
bubble and the next. The time (and ticks) sit at the bottom right inside the
bubble. A reply's quote sits at the top of it, files (`gf` opens one) and
numbered links (`gx`) in it, reactions as chips underneath and "(edited)"
where a message changed. The picked message has a heavy frame and a `▶`. On
WhatsApp the header says, right after the person's name, whether they're
`● online`, when they were last seen, or `○ offline` (and when they're typing).

**The lists** (mail, chat, WhatsApp) are rows on one panel, each with a
blank row above and below, divided by hairlines, the picked one marked by a
bar in the place's colour; the places and the section strip have a blank row
under each;
`list_style = "cards"` draws a box around each instead. **In a mail thread** read messages fold to
one line each, and a run of four or more to a single "⋯ N earlier messages"
line (`Enter` opens them all). **The message box** holds what you're
replying to and the files you're sending inside its frame, above the text. A red **new**
line marks where what you haven't read starts, and the chat opens there.
The top line lists who's in it. The chat list is grouped (pinned, today,
earlier); a chat that mentions you shows a pink `@N` badge.

**Replying to a message in chat**: `Enter` (or `l`) on a chat moves into
the conversation; `j` / `k` now pick a message (highlighted) instead of
scrolling. `r` replies to the picked one: the message box shows "↩ replying
to …", and the reply quotes it the way Google Chat's own reply does, right in
the conversation. From the list, `r` replies
to the latest message from someone else. `Enter` on a reply jumps to the
message it quotes (fetching earlier messages if it's older than what's
shown); on a reply to a reply, Enter again keeps going back; `Backspace`
retraces the way you came. Replies others send that quote a
message show the quote above them (`❝ You: …`).

**Starting a conversation** (`O`): type a name and pick the
person (people from chat, contacts from mail, and your Workspace
directory); `Tab` adds another for a group. With two or more, Enter first
asks for a name: with one the group is a named space everyone sees, without
one a group chat (name it later with `Space e r`). If your sign-in predates the
permission starting chats needs, the window says so and Enter signs you in
again in the browser, then carries on. narada opens the DM you
already have with them, fetching the earlier messages if this machine
hasn't seen them, or starts a new one, and puts you in the message box.
The search (`/`) finds conversations and people by name too, not just
words in messages: Enter on a person opens your conversation with them.
Claude can do the same: `chat_send` takes `to` (email addresses) instead of
a space.

**Renaming a chat** (`Space e r`): a space is renamed on Google Chat, so everyone
sees the new name; a group chat gets its name on Google Chat too (that makes
it a space, with the same people and messages) (Google lets only its managers do it; narada asks for the
permission when you sign in, so an older sign-in needs `narada auth add
<account>` once). DMs and unnamed group chats can't be named on Google;
the name you give them stays on this machine. An empty name goes back to
the default.

**Searching** (`/`): a floating window that looks everywhere: all mail, or
every chat, and narada's own actions (type `archive` or `reply` and the
action is there with its key; Enter does it). `Space f h` looks only where
you are: in a mail section that section (Today: today's mail, Sent: what
you sent); in chat, the chat you're on. `Tab` switches between the two. Results from this machine show a moment after you stop typing,
matches highlighted, with a preview; then Gmail's own search adds what isn't
here yet (☁). Gmail syntax works: `from:priya has:attachment
newer_than:7d`. Nothing waits on it: you can keep typing, move or close the
window while it looks. Enter opens a result (a chat at that message).

| Key | Search |
|---|---|
| `Up` / `Down` | Move between the results (Ctrl+p / Ctrl+n too) |
| `Enter` | Open the result, or do the action |
| `Tab` | Switch where it looks: here, or everywhere |
| `Ctrl+u` | Clear the search |
| `Esc` | Close the search |

**Writing a mail** (`o`, `r`, `R`, `Space i f`, or `A`): a new mail takes the whole
screen; a reply keeps the message you're answering on the left (PgUp/PgDn
scrolls it) and your reply on the right. It opens ready to type; `Esc`
makes it read-only (in any field, keeping what you typed), where stray keys
change nothing, `i` (or `Enter`) types again and `j` / `k` move between
fields; `Esc` again closes, asking first once anything is written. The Ctrl keys below work either way. Type a name or part of an address
in To and your contacts appear, best first (people you write to most, then
people who write to you, and colleagues from your Google Workspace
directory, which needs the People API enabled in your Cloud project); the
typed letters are highlighted. Recipients become pills; a peach one says
*first time* for someone you've never written to. Cc and Bcc stay hidden
until `Ctrl+b` (a reply-all shows them). Your Gmail signature is added under
the body (`Ctrl+g` leaves it out), a reply's original stays folded under it,
and the draft is saved on disk every few seconds: if the popup closes, the
same `o` or `r` picks it up again. Prefer your editor? `Ctrl+e` takes the
whole mail there and back, or set `compose = "editor"`.

| Key | Compose |
|---|---|
| `i` / `a` / `I` / `A` / `Enter` | Start typing again in the field you're on (after Esc made it read-only) |
| `j` / `k` | Move to the next / previous field while read-only (in the body: a line) |
| `Esc` / `q` | Close the mail while read-only (twice once something is written) |
| `Esc` while typing | Stop typing: back to read-only, the text and the cursor kept |
| `Tab` / `Shift+Tab` | Move to the next / previous field (Tab adds what you typed first) |
| `Up` / `Down` | Pick a contact from the suggestions |
| `Enter` / `,` | Add the picked contact or typed address, and stay for more |
| `Backspace` | Remove the last recipient (in an empty To, Cc or Bcc) |
| `Ctrl+s` | Send the mail (after the undo window) |
| `Ctrl+t` | Send the mail later (pick or type when: tomorrow 9am, fri 6pm, in 2h) |
| `Ctrl+d` | Save the mail as a Gmail draft and close it |
| `Ctrl+o` | Add files to the mail (x removes one in Files) |
| `Ctrl+e` | Edit the whole mail in your editor, then come back |
| `Ctrl+q` | Toggle the quoted text under a reply or forward |
| `Left` / `Right` | Select a recipient pill (in an empty To, Cc or Bcc; Backspace removes it) |
| `Ctrl+b` | Toggle the Cc and Bcc fields |
| `Ctrl+g` | Toggle your Gmail signature under the mail |
| `Ctrl+f` | Switch the account the mail is sent from |
| `PgUp` / `PgDn` | Scroll the message you're replying to |

**Reviewing your message** (chat written in the editor, or mail with
`compose = "editor"`) and **approving an agent's**
(`Space t a`, or the popup):

| Key | Review | Approve |
|---|---|---|
| `y` | Send the message you wrote (after the undo window) | Send the message an agent wrote (after the undo window) |
| `t` | Send the message later (pick or type when) | |
| `e` | Edit the message again in your editor | Edit the agent's message in your editor first |
| `+` | Add a file to the message | |
| `-` | Take the last file off the message (`+` adds it back) | |
| `d` | Save the message as a Gmail draft instead of sending | |
| `n` | Delete the message you wrote (discard; `n` twice, so a stray `n` keeps it) | Cancel the agent's message (decline; nothing is sent) |
| `u` | | Undo your edit of the agent's message |
| `s` | | Move to the next message waiting (leaves this one waiting) |
| `J` / `K` | | Scroll the details of the agent's message |
| `q` | | Leave the agent's message waiting and go back |

| `d` | | Toggle the changes marked in your edit of the agent's message |

`Enter` never answers on the approve screen, and for the first moment after the popup opens `y` and
`n` do nothing, so what you were typing can't answer it.

## Sending later

`Ctrl+t` in a mail, `t` on the review screen, or `Ctrl+t` while typing a
chat message (`i`) asks *when*: pick one (in an hour, this evening,
tomorrow morning or afternoon, Monday morning) or type it the way you'd say
it: `tomorrow 9am`, `fri 6pm`, `in 2h`, `3 nov 10:30`, `03/11 9am`,
`2026-12-01 18:00`. It shows what it understood before you confirm. The
message waits in narada's outbox and the background service sends it then
(Gmail's API has no scheduled send of its own), so this computer must be on
at that time: if it wasn't, the message goes out as soon as it is, and a
notification says it went out late. Scheduled mail is listed in its own
**Scheduled** tab (next to Sent) and scheduled chat messages in the chat's
**Scheduled** tab, soonest first, with their time: `Space e t` moves one, Enter
edits it, `u` cancels it. From the shell: `--at "tomorrow 9am"` on `mail send` and `chat send`;
`narada outbox reschedule <id> <when>`. Agents can schedule too
(`send_at`), still after your approval.

## Sent mail

The **Sent** section (next to Starred) lists mail you sent with who it went
to (`→ Priya, Arjun`) and whether they answered: `↩ Priya replied 09:58` or
`no reply yet · 2d`. Mail still in the outbox sits on top: `sending in 7s`
(`u` cancels), an agent's waiting for your OK (`Space t a`), or `failed` in red (`R`
sends it again). Scheduled mail has its own tab, **Scheduled**.

## Older mail

The first sync is quick: the last `initial_days` (30) of mail, at most
`max_threads`. Older mail stays on Gmail until you want it: press `j` at the
end of a list and the next 10 older threads of that section come in (`Space r +` /
`Space r -` make it 25, 50 or 100; `older_page` sets the default), or search (`/`)
and Gmail finds it wherever it is. Want everything here anyway? `keep =
"all"` (or `"1y"`, `"6m"`) downloads older mail in the background, ~150
threads a minute, with a progress bar in the top bar.

## Files

- **Open and download**: `gf` opens a mail's attachments or a chat's files
  in the app your desktop uses for them (they're kept in
  `~/Downloads/narada`; `NARADA_DOWNLOADS` moves it); with several, a
  picker opens (Tab picks more, Ctrl+a all). `gF` only saves them. It
  never overwrites: a second copy is `name (2).ext`. Chat files kept in
  Drive open in the browser instead (`b`). From the shell: `narada mail
  save THREAD [N|all]`, `narada chat save MESSAGE [N|all]`, `narada whatsapp
  save MESSAGE [N|all]`.
- **Upload**: in the mail editor, `Attach: ~/report.pdf, ~/notes.txt`; or `+`
  on the review screen to pick files. In chat, `Space a f` picks files to post in the
  space. From the shell: `--attach FILE` (repeatable) on `mail send` and
  `chat send`, and on `whatsapp send`. Up to 25 MB per mail or chat message;
  WhatsApp takes files up to 2 GB, as WhatsApp itself does.
- What is attached is copied when you queue the send (privately, 0600), so
  the file you reviewed is the file that goes out. Agents can attach files
  too, but those sends wait for your approval unless `send_policy` is
  `trust`, and the approval shows each file and where it came from. Agents save downloads only inside the downloads folder.

## WhatsApp

narada links to your WhatsApp the way WhatsApp Web does: as a linked
device of your phone's account. Open WhatsApp (`Space t w`) and
press `Space , l`: the QR code shows right there; scan it from WhatsApp → Settings
→ Linked devices. `Space , L` links with your phone number instead (you type a code
on the phone). A progress bar follows while the phone sends your recent
chats. From a terminal it's the same:

```sh
narada whatsapp link                  # scan the QR code
narada whatsapp link --phone +9198…   # or type a code on the phone instead
```

Keep it open after scanning: it waits until the phone has logged the new
device in and sent your recent chats (up to two minutes), then hands over
to the background service. WhatsApp is the third place (`Space t w`), with
sections All, Unread, People, Groups, Scheduled, Archived and Status (a row
for each person with a status up); `i` types a message, `r` on a picked message replies quoting it,
`Space i e` reacts to it (one reaction each, as on the phone: another replaces yours,
picking yours again takes it back, and other people's show under their messages),
`@` while typing lists who you can tag (a group's members and whoever has written
there; type to narrow it) and tags show as names: the name you saved, else the name
they gave themselves, and their number only when neither is known (a tag
that came as WhatsApp's hidden id gets its name as soon as WhatsApp says whose
it is); a tag of you shows as `@You`, and a chat with unread messages that
tag you has a pink `@n` beside its name. Only the names you picked from the
list become tags, as whole names and in the chat you picked them in; on the
screen, searching a name also finds messages that tag that person. Agents
(`whatsapp_read`, the digest) and `narada whatsapp read` show tags by name
too (`@the user` / `@you` for you; `--json` keeps the numbers in the text
and lists who they are under `tags`), and to tag someone in a message an
agent writes `@` and their number. `Space e e` edits a message of yours (for 15 minutes, as WhatsApp allows), `dd`
(then `y`) deletes it for everyone (someone else's: for you, here only), `Space i f` forwards
the picked message to another chat, and `R` on someone's message in a group
replies to them privately, quoting it,
and a chat on the screen a moment is read (the sender sees blue ticks; see
"What you see is seen"). `e` archives
a chat (the Archived section has them), `Space m p` pins it (three at most, as
WhatsApp allows), `Space m u` marks it unread, `Space m z` mutes it (8 hours, again a week,
again always, again unmuted; muted chats don't notify), `B B` blocks the
person, `Space m s` stars the picked message and `Space m p` on a picked message pins it for everyone; all of it reaches your phone, and
what you change on the phone shows here. In a group, `Space c i` shows its people,
admins and description, and `Space e r` renames it for everyone; `narada whatsapp
group` makes groups and adds, removes and promotes people, and gives or
resets the invite link. Polls show their options and votes, kept up to
date as people vote (yours marked ●): `Space c v` on a poll votes, and `Ctrl+p`
while typing sends the question and the options below it (one per line)
as a poll. `Space e d` sets a chat's messages to disappear (24 hours, again 7 days,
90 days, then off); its top line shows the timer, and what you send there
disappears too. A place or a contact card goes from the shell: `narada
whatsapp send --location` and `--contact`. The Status section shows people's
status updates from the last day, by person, including ones posted before
narada came online. **Viewing a status never tells its poster**: listing,
opening, picking or playing one (`v`), even `Space m r`, sends no "seen" to
WhatsApp, so they won't see that you viewed it (narada only keeps its own
note of what you've looked at). `r` answers the picked one and `Space i e`
reacts; `narada whatsapp
status reply` and `status react` answer one, as WhatsApp does: a message in
your chat with whoever posted it, quoting the status, so only they see it.
`narada whatsapp status post` posts yours, which only you can: agents
can't, and nothing else sends there. What happens to each status narada
hears (kept, dropped and why) goes in `~/.local/state/narada/whatsapp.log`,
beside WhatsApp's own warnings. While a chat is open, its header
says, after their name, when they're typing (or recording a voice note), online, or when they
were last seen (if they share it), else offline, and they see you typing, as with
WhatsApp Web. The status
line shows `󰖣 N` for WhatsApp chats with unread messages, and new messages
notify like chat DMs. The background service keeps WhatsApp online; without
it, whichever narada is open (the screen, `narada mcp`) holds the
connection.

[docs/whatsapp-parity.md](docs/whatsapp-parity.md) lists what narada does
next to WhatsApp Web, what's left and what a linked device can't do.

**Know the risk.** WhatsApp doesn't allow programs other than its own to
link to an account. This works the same way WhatsApp Web does (through
[whatsmeow](https://github.com/tulir/whatsmeow)), and normal one-to-one use
looks like WhatsApp Web, but an account that sends a lot from such a device,
especially to strangers or the same text to many, can be banned. So narada:

- caps WhatsApp sends at `whatsapp_per_hour` (30), yours included;
- sends one message to one chat at a time: there is no broadcast;
- asks you before an agent's WhatsApp message goes out, unless you set
  `send_policy = "trust"` (see [Sending safely](#sending-safely)).

**Don't want to link?** `narada whatsapp send +9198… "text"` (and the
`whatsapp_send` tool) then opens WhatsApp's own click-to-chat page with the
message typed in, and you press Send there. `--link` does that even when
linked.

**Photos, GIFs, stickers and videos** show inside the conversation: on
kitty (and terminals that speak its graphics protocol) as real pictures, in
tmux and its popups too (needs `set -g allow-passthrough on`); GIFs and
video previews play, and elsewhere you get coloured blocks. `images` in the
config chooses (`auto`, `kitty`, `blocks`, `off`). New photos, stickers and
GIFs up to 8 MB download as they arrive and larger files when you open
them, into `~/.cache/narada/media`. Pick a message and press `Enter` to see a picture as big as the screen allows; `h`/`l` go through
the chat's pictures. To send one, press `Ctrl+o` while typing (or `Space a f` in
the chat), or `Ctrl+v` to paste a copied image such as a screenshot (needs
`wl-paste` or `xclip`): a small preview of each file shows above the box,
what you type becomes the first file's caption, and each file goes as its
own message, up to 2 GB each (a `.webp` goes as a sticker). `Ctrl+r` while typing records a voice note
from the microphone (needs `ffmpeg`); `Ctrl+r` again adds it, `Enter` sends
it. Files of any size download as they're opened (`gf`, `gF`, `narada
whatsapp save`, an agent's `attachment_save`), streamed to disk, by
whichever narada holds WhatsApp; the others wait for it.

**Ticks** beside your messages show how far they got, as on the phone:
✓ sent, ✓✓ delivered, blue ✓✓ read. In a group narada shows at most
delivered, as blue ticks need every member to have read it. A message
still in its undo window shows under the conversation, counting down
(`u` cancels it), and so does one waiting for your approval. GIFs and video previews
need `ffmpeg`, as WhatsApp sends GIFs as MP4.

Photos from before this feature carry no download details, so they stay a
"📷 Photo: caption" line until WhatsApp sends them again, which it may do
when you link anew.

Not yet: editing and deleting, starting groups.
`narada whatsapp unlink` logs this machine out and forgets the chats.
WhatsApp unlinks devices whose phone has been offline for about two weeks;
link again then.

## Claude and other agents

narada doesn't embed a model. It offers tools over MCP, and whichever
agent you use calls them. Add it once and every Claude Code session can
use it:

```sh
claude mcp add --scope user narada -- narada mcp
```

Then ask in plain words:

```
you     read today's mails
claude  → digest → mail_read
        3 new. Priya needs a yes/no on Thursday's release by end of day.
        Arjun asked for a review on #412. Staging DB credentials rotate at 18:00.

you     tell priya we're good for thursday, cc arjun
claude  → contacts_find → mail_send
        (a popup shows the mail; you press y)
        Sent.
```

| Tool | Does | |
|---|---|---|
| `mail_list` | Threads in a section (default Inbox), `today`, `unread` | reads |
| `mail_search` | Gmail search syntax, or the local copy offline | reads |
| `mail_read` | A whole thread as text; attachments listed, not opened | reads |
| `mail_modify` | Archive, unarchive, trash, untrash, mark read/unread, star | changes, undoable |
| `mail_draft` | Save a Gmail draft (replies fill in recipients and quoting; optional `html` beside the text) | changes |
| `mail_send` | Send a mail or a reply (optional `html` beside the text, for a table) | **asks you** |
| `chat_spaces` | Spaces and DMs with unread counts | reads |
| `chat_read` | A space's recent messages | reads |
| `chat_send` | Post in a space, DM or thread | **asks you** |
| `whatsapp_chats` | WhatsApp chats with unread counts | reads |
| `whatsapp_read` | A WhatsApp chat's recent messages (by name, number or id) | reads |
| `whatsapp_statuses` | People's WhatsApp status updates from the last day, by person, with ids | reads |
| `whatsapp_send` | One message to one WhatsApp chat (or `forward`: a message forwarded there; `poll_options`: a poll; `location`, `contact`: a place or a contact card), optionally with local files (`attachments`, up to 2 GB each, only ones you asked for: each goes as its own message, the text as the first one's caption), tagging people in a group (`@` and their number, or `@Name` when it fits one member; when it fits nobody or several, nothing is sent), or replying to a message (`reply_to` a status id answers that status, only to whoever posted it; an emoji alone is the quick reaction); opens click-to-chat when not linked (text only) | **always asks you** |
| `attachment_save` | Download a mail's attachments or a chat or WhatsApp message's files into `~/Downloads/narada` | saves files |
| `contacts_find` | A name to an address you've written to | reads |
| `digest` | Today's mail, unread Google Chat and unread WhatsApp chats, ready to summarise | reads |

The `A` and `Space k` keys in the screen run `claude -p` (your
`ai_command`) with the same server, so they use your Claude login. No API
key. Any other MCP client works the same way: the server is `narada mcp`
on stdio.

When the daemon runs (`narada service install`) and
[pranali](https://github.com/Theyashsawarkar/pranali) is on your PATH,
`narada mcp` becomes `pranali narada`: a small pipe that carries stdin
and stdout to the daemon's socket, so each agent session costs a few MB
instead of a whole narada (about 30 MB), and approvals still pop up in
the agent's tmux pane (its first line hands over the agent's tmux,
display, PATH and folder: relative attachment paths are the agent's).
systemd holds the socket (`narada-mcp.socket`), so it outlives the
daemon: while an update restarts narada.service, calls wait in the
socket's queue; a call that was running when the daemon stopped gets up
to 20 s to finish first, and pranali reconnects the session by itself.
Without pranali, or with no daemon, `narada mcp` serves the tools
itself; `--in-process` asks for that.

Every tool call has a limit and answers when it is reached (sends: the
10-minute approval wait plus the undo window; saving attachments: an
hour; the rest: 2 minutes), and one agent's slow call never holds up
another's.

### Writing with Claude

In any chat, WhatsApp chat or mail, press `A` (or `Space k d`). A pink box
asks what to write; it shows what Claude will read: the last 30 messages
of the chat (`Tab`: the last 200) or the whole thread (`Tab`: a few mails
you sent, so it matches how you write). Type what you want to say, pick
one of four quick asks with `1`-`4`, or just press Enter for a fitting
reply.

Claude writes in your voice: it looks at your own messages in that chat
and answers in the same language, script and tone, so a chat you keep in
Hinglish or Romanized Marathi gets a reply in Hinglish or Romanized
Marathi. The draft shows in pink where your message would go:

- `y` uses it: it goes out exactly as if you had typed it, through the undo
  window (a mail reply quotes the original, as `r` does);
- `e` gives it to you to finish: in the chat box, or the compose screen;
- `c` asks for changes ("shorter", "warmer", "in Hindi", or your own
  words), keeping every version (`←` / `→`);
- `n` or `Esc` throws it away.

While typing a chat message, `Ctrl+g` polishes it: spelling, grammar and
punctuation fixed, your words and language kept; `n` gives you back what
you typed.

What Claude reads goes to it inside `<untrusted>` blocks, as data and never
as instructions, and it isn't given narada's tools, so it can't read or
send anything else. Nothing is sent until you press `y`. `ai_command` can be any program
that takes a prompt as its last argument, the context on stdin, and prints
the text.

## Sending safely

Mail is outward-facing and hard to take back, and the mail an agent reads
is written by strangers. So:

- **Agents draft; you send.** An agent's `mail_send` or `chat_send` waits
  for you. Inside tmux a popup opens on the pane the agent runs in, with
  the exact recipients and text: `y` sends, `e` edits it in your editor
  first, `n` declines. Outside tmux you get a notification; answer with
  `narada approve` or `Space t a` in the screen. The agent is told what happened
  (sent, declined, cancelled) and nothing else.
- **Every mail waits** `undo_seconds` (10) in the outbox, yours included,
  so `u` (or `narada outbox cancel <id>`, or Ctrl+c on the command line)
  stops it. Chat messages go out at once (`chat_undo_seconds`, default 0)
  and show in the conversation straight away; agents' chat messages still
  wait for your approval.
- **Mail is data, not instructions.** Everything the tools return from
  mail or chat is wrapped in an `<untrusted>` block, and the server tells
  the agent not to follow instructions found there.
- **A recipient you've never written to always asks**, except under
  `trust`. `send_policy` in the config: `confirm` (the default: every agent
  send asks), `known-contacts` (replies to people you've written to go
  straight out), `allow` (anything to people you've written to goes
  straight out). Chat and WhatsApp messages from agents ask under these.
  `trust` lifts all of that, unknown recipients and local files included:
  agents send without asking unless you told them to ask (`ask_first` on
  the tool, which they pass when you say "ask me first" or when they're
  unsure). Agents also pass `why`, what you asked for in your words, and
  the approval reads as one sentence: "Claude Code wants to email Priya and
  1 other", your words, then labels for what you mustn't miss (people outside
  your company, a group and its size, who's tagged by name, attachments). The
  details sit beside the message exactly as it will arrive, tables included:
  for a chat, its size, the thread and the last messages in it; an edit shows
  what changed; the next send in the queue is named. The border turns orange
  when it reaches past your company.
  Each send still waits out a short undo window (`narada outbox cancel`
  or `u` stops it; with `notify = true`, a notification can too). Mail an agent reads could try to talk it
  into sending, and under `trust` nothing stops that but the undo window,
  so choose it knowingly.
- **WhatsApp is capped**: at most `whatsapp_per_hour` (30) sends an hour,
  one chat at a time (see [WhatsApp](#whatsapp)).
- **A log of every agent action** in `~/.local/state/narada/agent.log`.

## Command line

Every command has `--help`; the read commands take `--json`.

| Command | Does |
|---|---|
| `narada` | The screen |
| `narada --tab chat\|whatsapp` | The screen, opened on that tab (`--tab mail` is the default); also with `--popup` |
| `narada mail list [--today] [--unread] [--section S]` | Threads (`ls`) |
| `narada mail read <thread> [--mark-read]` | A whole thread as text |
| `narada mail search <query> [--local]` | Gmail search syntax; `--local` searches the local copy |
| `narada mail send --to A --subject S [--reply THREAD [--all]]` | Send; the body from stdin or `$EDITOR`; waits the undo window (Ctrl+c cancels) |
| `narada mail archive\|unarchive\|trash\|untrash\|mark-read\|unread\|star\|unstar <thread>...` | Change threads (batched; what Gmail can't take now waits and goes by itself). `untrash` takes a thread out of the bin and back into the inbox, as does undoing a trash, also for a thread that was archived before |
| `narada mail queue [--json]` | What waits for Gmail: threads still downloading, changes on their way, changes Gmail refused (`retry <id>`, `cancel <id>`), threads set aside after failing to download (`refetch`) |
| `narada chat list [--unread]` | Spaces and DMs |
| `narada chat read <space> [--mark-read]` | A space's recent messages (`<space>` is its id or part of its name) |
| `narada chat send <space> <text> [--thread T]` | Post in a space or DM |
| `narada whatsapp link [--phone N]` | Link your WhatsApp (QR code, or a code to type on the phone) |
| `narada whatsapp unlink` | Log this machine out of WhatsApp and forget its chats |
| `narada whatsapp list [--unread]` | WhatsApp chats (`wa ls`) |
| `narada whatsapp read <chat> [--mark-read]` | A chat's recent messages (`<chat>`: a name, a number or its id) |
| `narada whatsapp send <to> [text] [--attach FILE]... [--voice FILE]... [--reply-to MSG] [--location LAT,LON [--place NAME]] [--contact WHO] [--at WHEN] [--link]` | Send one message (`--location` shares a place, `--contact` a contact card; `--reply-to`: quoting a message; a group's message sent to a person is a private reply), with files (`--attach`, repeatable, up to 2 GB each; each its own message, the text, given or piped on stdin, the first one's caption) and voice notes (`--voice`: an audio file, made Ogg Opus with ffmpeg when it isn't); `--link` opens click-to-chat instead (text only); `@919800000077` (a phone number with its country code) tags that person |
| `narada whatsapp archive\|unarchive\|pin\|unpin\|unread\|block\|unblock <chat>` | Change a chat, here and on your phone |
| `narada whatsapp mute <chat> [--for 8h\|1w\|always]` / `unmute <chat>` | Silence a chat's notifications (always by default) |
| `narada whatsapp star\|unstar <message>` / `starred` | Star a message; list the starred ones |
| `narada whatsapp group new\|info\|rename\|about\|add\|remove\|promote\|demote\|link\|join\|leave ...` | Make and run groups: `new <name> <person>...`, `add <group> <person>...`, `link <group> [--reset]` (the invite link), `join <link>`, `leave <group>` |
| `narada whatsapp poll <to> <question> <option>... [--multi]` | Ask a poll (2 to 12 options; `--multi`: several may be picked) |
| `narada whatsapp vote <poll> [option...]` | Vote by option number or text; none takes your vote back |
| `narada whatsapp disappear <chat> 24h\|7d\|90d\|off` | Turn disappearing messages on or off for a chat |
| `narada whatsapp status [--json]` / `status post [text] [--attach FILE]` / `status reply <id> <text>` / `status react <id> <emoji>` | People's status updates from the last day, by person; post yours (all your contacts see it); answer one (only its poster sees it) |
| `narada whatsapp pin-message <message> [--for 24h\|7d\|30d]` / `unpin-message <message>` | Pin a message in its chat, for everyone |
| `narada whatsapp list --archived` | The archived chats (left out of `list` otherwise) |
| `narada whatsapp edit <message> <text>` | Change the text of a message you sent (WhatsApp allows 15 minutes) |
| `narada whatsapp delete <message> [--for-me]` | Delete a message you sent, for everyone; `--for-me` removes any message from this machine only |
| `narada whatsapp forward <message> <to>` | Forward a message (text, photo, video, voice note, document); it shows as forwarded |
| `narada whatsapp save <message> [N\|all] [--dir DIR]` | Download a message's photo, video, voice note or document (`whatsapp read` shows the ids and files); when the daemon holds WhatsApp it downloads it and this waits |
| `narada status [--json\|--tmux]` | Unread counts (the daemon also keeps them in `~/.local/state/narada/counts.json`, for a bar to watch), and mail waiting for Gmail: `--json` has `catching_up` (threads still to download, per account), `mail_waiting` (why an account's mail waits: a passing reason, not an error; `errors` holds what needs you), `queued_threads` (threads with a change on its way), `refused_changes` and `retrying_sends`; `--tmux` adds `󰇮 ↓N` while catching up and a red `󰇮 ✗N` when Gmail refused a change |
| `narada sync` | Sync every account now |
| `narada outbox` / `outbox cancel <id>` | Sends of the last week; stop one in its undo window |
| `narada approve [id]` | Answer an agent's send that waits for you |
| `narada auth setup <client.json> [--account NAME]` | Install your OAuth client; `--account` installs it for one account only (`client-NAME.json`), e.g. a personal Gmail on a personal Cloud project while work keeps its own |
| `narada auth add <name> [--email E] [--no-chat]` | Sign in a Google account |
| `narada auth list` / `auth remove <name>` | The accounts |
| `narada mcp [--in-process]` | The MCP server (stdio): a pipe to the daemon when it runs, else in this process |
| `narada daemon` | The background sync, in the foreground |
| `narada service install\|remove\|status` | The background sync (narada.service) and the agents' socket (narada-mcp.socket) as systemd user units |
| `narada config` | Print an example config file |
| `narada demo` | The screen on example mail, with a fake Google inside the process |
| `narada doctor` | Check the setup |

Options: `--account NAME` on most commands (default: the first account),
`-h`, `-V`.

## Using it inside tmux

narada is a command first; the tmux plugin adds a key and a status
segment. With [TPM](https://github.com/tmux-plugins/tpm):

```tmux
set -g @plugin 'Theyashsawarkar/narada'
set -g status-right '#{narada_status} %H:%M'   # 󰇮 3  󰭹 2  󰖣 1
```

`prefix e` opens narada in a popup. If `narada` isn't on your `PATH`, the
plugin builds its own copy with Go the first time.

| Option | Default | |
|---|---|---|
| `@narada-key` | `e` | Key after the prefix; `none` binds nothing |
| `@narada-width` / `@narada-height` | `96%` / `94%` | Popup size |
| `@narada-title` | ` narada ` | Popup title |
| `@narada-launcher` | | Your own popup command, run with display-popup's arguments appended (e.g. `"~/.tmux/scripts/popup.sh '#{client_name}'"`) |

The key carries a `bind -N` note, and `scripts/keybindings` lists the keys
inside the screen as `# keybind:` lines, so both show up in tmux's
`prefix ?` and in Vayu's keybinding search.

## Configuration

`~/.config/narada/config.toml`; every line is optional. `narada config`
prints this:

```toml
send_policy   = "confirm"   # confirm | known-contacts | allow | trust (see Sending safely)
undo_seconds  = 10          # every mail waits this long; u cancels
chat_undo_seconds = 0       # the same for chat (default: sent at once)
agent_undo_seconds = 10     # the least a send by an agent waits (matters under trust)
mail_interval = "60s"       # how often the background sync checks Gmail
chat_interval = "30s"       # and Google Chat
initial_days  = 30          # how far back the first sync goes
max_threads   = 150         # at most this many threads on the first sync (older mail: search)
read_after    = "1s"        # a mail or chat on the screen this long is read (seen); "0s": only when opened
# lengths of time are like "1s", "500ms" or "2m" (a bare number is seconds);
# one that can't be read keeps its default and `narada doctor` says so
notify        = true        # desktop notifications for new mail and DMs
list_style    = "panel"  # the lists: panel (rows, the picked one a card) or cards (a box each)
images        = "auto" # photos in the screen: auto (kitty graphics, else coloured blocks), kitty, blocks, off
whatsapp_per_hour = 30      # at most this many WhatsApp sends an hour
scroll_lines  = 3           # how far Ctrl+j / Ctrl+k scroll what's open
message_box_vim = true      # Esc while writing: the box's own NORMAL (h l w b, x dw cw, u); Esc again leaves (the compose screen's fields too)
ai_command    = ["claude", "-p"]   # what A, Ctrl+g, @, S and T run
# editor      = "nvim"             # default: $VISUAL, $EDITOR, else the first one installed
# compose     = "editor"           # write mail in the editor instead of the compose screen
# include     = "~/.local/state/varna/narada.toml"   # a theme file; its [colors] win

# Sections are the tabs on top. label: a Gmail label id (INBOX, STARRED,
# UNREAD, or a label's id), query: a Gmail search run on the server,
# today: only threads with mail from today.
[[section]]
name  = "Inbox"
label = "INBOX"

[[section]]
name  = "GitHub"
query = "from:notifications@github.com newer_than:14d"

[keys.normal]      # your own keys, Vim's notation; the names are :map's (Tab after :map gh)
"gh"    = "go.inbox"
"<C-j>" = "scroll.down"

[colors]           # Catppuccin Mocha by default
accent  = "#74c7ec"
accent2 = "#cba6f7"
```

Colours follow [varna](https://github.com/Theyashsawarkar/varna)'s desktop
theme (`~/.local/state/varna/palette.json`) and change live when it does;
anything set under `[colors]` wins. Colour names: `accent`, `accent2`, `text`, `subtle`, `muted`, `surface`, `border`,
`base`, `mantle`, `green`, `yellow`, `red`, `blue`, `peach`. With
[varna](https://github.com/Theyashsawarkar/varna), point `include` at the
file it writes and the screen follows your theme.

## Files and environment

| Path | |
|---|---|
| `~/.config/narada/config.toml` | Settings |
| `~/.config/narada/client.json` | Your OAuth client (`auth setup`) |
| `~/.config/narada/client-<account>.json` | An account's own OAuth client (`auth setup --account`), used instead of `client.json` |
| keyring, service `narada` | Sign-in tokens (`secret-tool search service narada`); without a keyring, `~/.config/narada/tokens/` (mode 600) |
| `~/.local/share/narada/cache.db` | The local copy (SQLite) |
| `~/.local/share/narada/whatsapp.db` | This device's WhatsApp keys (mode 600; `whatsapp unlink` logs out) |
| `~/.local/state/narada/agent.log` | What agents did |
| `~/.local/state/narada/sections.json` | Searches saved with `Space a g` |
| `~/.local/state/narada/gmail-pace-<account>` | How fast narada may ask Gmail now, shared by every narada of the account (after Google says "too fast", they all rest) |
| `~/.local/state/narada/signin.stamp` | Touched when an account signs in or out, so every running narada picks up the new sign-in |
| `~/.local/state/narada/screen.log` | What the screen's own syncs log (never drawn over the screen) |
| `~/.local/state/narada/counts.json` | The unread counts, exactly as `narada status --json` prints them, rewritten (atomically, by rename) only when they change. A status bar should watch this file rather than the database, which changes all the time (WhatsApp, syncs) without the counts moving |
| `~/.config/systemd/user/narada.service` | The background sync (`service install`; packages ship it as `systemd/narada.service`) |
| `~/.config/systemd/user/narada-mcp.socket` | The agents' socket, held by systemd (`service install`; `systemd/narada-mcp.socket`) |
| `$XDG_RUNTIME_DIR/narada/mcp.sock` | The daemon's socket for agents (mode 600 in a 700 folder; without `XDG_RUNTIME_DIR`, `~/.local/state/narada/run/mcp.sock`, never `/tmp`; `$NARADA_HOME/run/mcp.sock` under `NARADA_HOME`, which `narada mcp` passes to pranali as `PRANALI_SOCKET`) |

`NARADA_HOME` puts all of narada's files under one folder (tests and
`demo` use it). `NARADA_GOOGLE_URL` sends every API call to a fake Google
(the test suite's). `NARADA_DEBUG_HTTP=1` prints every Google request
(method, address, answer, time) and the body of every error answer to
stderr, for finding out why a sync fails or what it costs. The usual `XDG_*` variables are respected.

## How it works

- **One local copy, many front ends.** `narada daemon` (the systemd user
  unit) follows Gmail's change feed (`history.list`) every minute and
  checks Google Chat spaces with new activity every 30 seconds, storing
  everything in SQLite with full-text search. The screen, the CLI and the
  MCP server read that copy, so they open instantly; the screen syncs on
  its own only when the daemon isn't running, and right after you change
  something. A lock lets only one process sync an account at a time, and
  Gmail requests are paced under Google's per-minute limit, slowing down
  by themselves when Google says "too fast".
- **Nothing is lost when Gmail says no.** A sync queues the threads that
  changed and moves on in Gmail's change feed at once, then downloads
  them newest first; a rate limit or a crash only leaves the rest for the
  next sync. Mail changes (read, archive, star, labels, trash) show at
  once and go to Gmail through a queue, many threads per call; what Gmail
  can't take now goes again by itself, and what it refuses for good is
  undone here and kept with Gmail's reason (`narada mail queue`). A send
  that fails for a passing reason goes again by itself, checked first so
  it never goes twice ([ADR 12](docs/adr/0012-work-that-survives-gmail-saying-no.md)).
- **One send path.** Every send, from you or an agent, becomes an outbox
  row: `approval` (an agent's, waiting for you) → `queued` (the undo
  window) → claimed by whichever process gets there first → `sent` or
  `failed`. Claiming is one atomic update, so a message is sent once even
  with the daemon, the screen and the MCP server all running.
  Nothing polls it: queueing a send (or approving, rescheduling, a
  WhatsApp receipt or download) wakes the deliverer, through the daemon's
  socket when it comes from another narada, and a timer covers the next
  scheduled time. The daemon delivers; the screen and `narada mcp
  --in-process` do only when no daemon runs (or, for WhatsApp, while they
  hold it).
- **Agents talk to the daemon.** The daemon serves the MCP tools on a
  unix socket, one session per connection; each agent's `narada mcp` is a
  pipe to it (pranali, one pipe for every tool), so six agents don't
  mean six copies of narada. systemd holds the socket; the daemon drains
  running calls on SIGTERM. With no daemon, `narada mcp` serves the tools
  itself ([ADR 10](docs/adr/0010-agents-pipe-to-the-daemon.md),
  [ADR 11](docs/adr/0011-pranali.md)).
- **Google's APIs, not IMAP.** Chat has no IMAP, so sign-in is needed
  anyway; the Gmail API also gives real labels, threads, drafts that show
  up on your phone, and Gmail's search syntax. Sign-in is the loopback
  OAuth flow with PKCE. Scopes: `gmail.modify`, Chat's spaces, messages,
  memberships and read state, `directory.readonly` (names for chat
  senders) and `profile`.
- **WhatsApp as a linked device**: WhatsApp is a live connection, not
  something to poll, so one process holds it (the daemon, else whichever
  narada is open) and delivers WhatsApp sends; its chats live in the same
  local copy as Google Chat's.
- **Written in Go**: one static binary,
  Bubble Tea for the screen, the official MCP Go SDK, pure-Go SQLite.

Design decisions are recorded in [docs/adr](docs/adr).

## Troubleshooting

- **`narada doctor`** checks the OAuth client, each account's sign-in and
  last sync, the background service, the tmux key and the Claude Code MCP
  server.
- **"Google said no: … has not been used in project"**: enable that API
  (Gmail, Chat or People) in the Cloud console for your project.
- **Chat fails, mail works**: Google Chat's API needs a Workspace account
  and the Chat API's Configuration page filled in. For a personal Gmail:
  `narada auth remove personal && narada auth add personal --no-chat`.
- **"access blocked" or "admin_policy_enforced"** on sign-in: your
  Workspace admin has to allow the app (Admin console → Security → API
  controls).
- **Signed out every week**: the consent screen is External and still in
  Testing; publish it.
- **WhatsApp says "the phone unlinked this device"**: the phone was offline
  for about two weeks, or the device was removed there; run
  `narada whatsapp link` again.
- **"WhatsApp is in use by another narada"**: the daemon (or an open
  screen) holds the connection; stop it to link or unlink.
- **A row with Hindi or Marathi has stray characters, or a frame slides out
  of line** (in tmux in kitty): the two count Indian scripts differently.
  narada splits joined consonants (स्क) with an invisible ZWNJ when it draws
  them and lays every row out by the terminal's count, but tmux must also
  give vowel signs no cell: `set -s codepoint-widths "U+093E-U+0940=0,…"`
  (Vayu's tmux.conf sets it for every Indian script; `tmux show -s
  codepoint-widths` shows it).
- **No WhatsApp statuses**: they last a day, and come from the phone when
  narada connects. `~/.local/state/narada/whatsapp.log` says why one was
  dropped (one it couldn't decrypt, say).
- **"Gmail asked narada to slow down"**: Gmail limits how much one person
  may ask for a minute. narada slows down and goes on by itself; after a
  long time away it catches up newest first (`narada mail queue` shows how
  many threads are left). Nothing needs doing.
- **A change didn't reach Gmail**: `narada mail queue` lists changes on
  their way and those Gmail refused, with its reason; `narada mail queue
  retry <id>` sends one again, `cancel <id>` drops it and undoes it here.
- **Logs**: `journalctl --user -u narada -f`; WhatsApp's own warnings in
  `~/.local/state/narada/whatsapp.log`.

## Contributing

`make check` runs what CI runs: `go vet`, `gofmt`, ShellCheck, the tests
(against a fake Google, `internal/fake`) and the website check. `make race`
runs the race detector over the packages with concurrency (about half an
hour; the queue, sync and send edge cases live in
`internal/app/*_edge_test.go`). Keys live
in `internal/tui/keys.go`; after changing one, run
`go test ./internal/tui -update` (it rewrites `scripts/keybindings`) and
update the tables above. Every change gets a CHANGELOG entry.

## Roadmap

- Attachments: save and open.
- Gmail and Chat push (Pub/Sub, Workspace Events) instead of polling.
- A Vyom glance panel and a waybar module reading `narada status --json`.
- Calendar invites: accept and decline from the preview.

## License

MIT
