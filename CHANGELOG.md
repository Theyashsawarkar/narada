# Changelog

Newest first.

## Unreleased

- **WhatsApp tags reach the person.** A tag in a file's caption, and in an edited message, was only text: nobody was notified. And most groups now know their members by a hidden id, where a tag by phone number does nothing. narada now asks the group how it names its members and tags each person that way; you still write `@` and the phone number. An edit that arrives with a tag shows the person's name, not a hidden id.
- **An agent's "@Name" is a real tag.** An agent that wrote `@Asha` in a group sent plain text that notified nobody, and nothing said so. narada now finds the member by name and tags them; when nobody or several members fit, it doesn't send and tells the agent.
- An update no longer leaves the agents' socket closed: the installer stopped the daemon but not its socket, so an agent's call at that moment started it again and the socket could not be restarted.

## v0.16.3 -- 2026-12-27

- **A stop takes a moment, not 10 to 20 seconds.** Newer agents (MCP 2026-07) keep one request, `subscriptions/listen`, open for as long as they're connected. It was counted as a call still running, so every stop, and with it every shutdown of the laptop, waited for it until its limit. (A message waiting for your approval still gets its 20 s.)

## v0.16.2 -- 2026-12-24

- **Mail goes out under your name.** narada sent from the bare address, so many inboxes showed `theyashsawarkar@gmail.com` instead of a name. The From line now carries the name Gmail sends as (Settings → Accounts → "Send mail as"), else your Google profile name: `"Yash Sawarkar" <you@gmail.com>`.

## v0.16.1 -- 2026-12-24

- **Subjects arrive exactly as written.** A subject with a character outside plain ASCII (an en dash, an emoji, Hindi) was sent as encoded chunks cut every 45 bytes, even inside an English word, and Gmail shows a space at such a cut ("FacultyDek ho"). English words now stay plain and only the other words are encoded, folded at spaces; checked against Gmail itself.
- **An agent's draft or send lists its attachments.** The preview a mail tool returns said `Attached:` with no name for a file given by its path.

## v0.16.0 -- 2026-12-24

- **Add and switch Google accounts without leaving the screen.** `Space g A` (or `:signin`) opens the sign-in over the screen: it offers `personal` (mail only) when there is none yet, else a fresh name, `Tab` switches work ↔ personal Gmail, and `Esc` goes back to your mail; after the first sync the screen shows the new account (`Space g a` switches, as before). An account Google signed out of signs in again the same way: the red "signed out" note now says `Space g A`.
- **Each account can have its own OAuth client.** `narada auth setup <client.json> --account NAME` (or `c` in the sign-in opened from the screen) installs a client for one account only, as `~/.config/narada/client-NAME.json`; the others keep `client.json`. So a personal Gmail can sign in through a personal (External) Cloud project while a work account keeps its Workspace (Internal) one, which Google refuses to anyone outside the organisation (`Error 403: org_internal`).
- **A privacy policy and terms**, on the site (privacy.html, terms.html) and in the repository (PRIVACY.md, TERMS.md), for Google's OAuth consent screen.
- **WhatsApp: Office files arrive as Office files.** An .xlsx, .docx or .pptx is a zip inside, so it went out as `application/zip` and WhatsApp offered to open it in a browser; when sniffing finds only a container (zip, octet-stream, plain text) the file's extension now decides the type (.xlsx, .docx, .pptx, .xls, .doc, .csv, then the system's table).

## v0.15.2 -- 2026-12-07

- **Google Chat: what you read is read on the phone and the web too.** A chat seen on the screen (or read by an agent) up to its newest message left that message unread in Chat's own read state, which keeps microseconds where narada keeps milliseconds; the read time now covers the whole millisecond. A chat marked read or unread while Chat couldn't be reached (the network down, Chat having a bad moment) changed only here, and a later sync that brought a new message brought the old ones back as unread; the read state now waits (schema v26, `chat_read_pending`) and goes with the next sync, and syncs meanwhile keep what you did. Marking several chats read or unread tries every one, even when Chat refuses one.

## v0.15.1 -- 2026-12-07

Everything in v0.15.0 (whose release build stopped on a test file left out of the repository), and Esc in the compose screen.

- **The compose screen's read-only mode reaches every field.** A mail still opens ready to type; `Esc` while typing now goes to read-only in To, Cc, Bcc and Subject as in the body (the text and cursor kept), where stray keys change nothing, `i` (or `Enter`, `a`, `I`, `A`) types again, `j` / `k` move between fields (in the body, lines) and `Esc` (or `q`) closes the mail, asking first once something is written. Keys typed in a quick burst count one at a time. The Ctrl keys (`Ctrl+s` send, `Ctrl+t`, `Ctrl+o`...) work either way; `message_box_vim = false` turns read-only off.
- **One Esc no longer throws away a mail with only recipients or a subject.** A mail counted as empty, and was discarded at the first Esc, while its body was empty; a recipient or a subject you added now counts as written, so Esc asks first (and the draft is kept on disk).

## v0.15.0 -- 2026-12-07

Mail that keeps coming whatever Gmail says (ADR 12), and what you see is seen (ADR 13).

- **Tags on WhatsApp show who they are.** A tag that came as WhatsApp's hidden id (most tags in groups now) showed as a long number; it gets its person's name as soon as WhatsApp says whose it is, and messages already here are fixed then too. A tag of you shows as `@You`, and WhatsApp chats get the pink `@n` badge for unread messages that tag you, as Google Chat spaces have. Sending: a name you picked from the `@` list becomes a tag only as a whole name (picking `@Dana` no longer changes `@Danae`), and only in the chat you picked it in. An "@" and number inside a link or an address isn't a tag, and the `@n` badge counts only whole names or numbers (`@Priyanka` no longer counts as a mention of Priya, on Google Chat too).
- **What you see is seen.** A mail, a Google Chat space or a WhatsApp chat you go to and that stays on the screen a moment (`read_after`, default a second; `"0s"` keeps the old way, read only when opened) is marked read and seen, opened or just moved to in the list; a reply that arrives while the chat is on the screen is seen once it has been drawn a moment, without answering it (before, a chat was only marked seen when you went into it or replied). Only what was drawn is marked (read receipts and Chat's read time go up to the newest message shown; a thread with a mail not drawn yet waits), and a chat scrolled up isn't seen until you're at its end. Moving on within the moment marks nothing, nor does what the list moved under the cursor (the Unread section keeps what you read there listed until you leave it), a popup over the right pane, a terminal without focus, or a tmux window or pane you aren't on. Marking a mail read (shown on the screen, opened, read by an agent or by `narada mail read`) now marks only the messages shown, by their ids, never the whole thread at Gmail: a reply that reached Gmail but isn't here yet stays unread and comes in unread (before, it could arrive already read). On the screen, search finds WhatsApp messages that tag someone by that person's name.
- **Agents and the CLI read WhatsApp tags by name**: `whatsapp_read`, the digest, `whatsapp_chats`, statuses and `narada whatsapp read`/`starred` write `@Name` (`@the user` or `@you` for you); `--json` adds `tags` (each number, its name, whether it's you). `whatsapp_send` tells agents how to tag (`@` and the number). Reading a chat with `mark_read`/`--mark-read` marks it read up to the newest message shown, not one that came after.
- **A typo in a length of time no longer stops narada.** `read_after`, `mail_interval` or `chat_interval` that can't be read (`"abc"`, `"5x"`) keeps its default and `narada doctor` says so, as does a negative one; a bare number (`read_after = 5`) is seconds. Before, narada, its agent tools and the tmux bar all stopped with a parse error.
- **A send whose answer was lost says "not confirmed yet"** (to you and to agents), not "not sent yet": an earlier try may already have reached Gmail. It still goes by itself, never twice.
- **Putting back a refused change puts back each message as it was.** A refused mark-read or unstar used to give every message of the thread the thread's labels (all unread, or all starred) until the next sync; narada now remembers each message's labels with the change, puts back only the messages a change named, and leaves alone a label another device changed meanwhile. Remembering them reads labels only, so a large selection reacts at once.
- **Taking a thread out of the bin puts it back in the inbox, at Gmail too.** Gmail's untrash only takes it out of the bin (it doesn't return it to the inbox), so undoing a trash, `narada mail untrash` or an agent's untrash left the mail archived on every other device while narada showed it in the inbox. narada now adds the inbox label as well.
- **Archiving or trashing doesn't read the next thread.** The thread that slides under the cursor after `e`, `dd`, `u` or `Ctrl+r` isn't marked read until your next key: you didn't go to it.
- **A change waiting behind your own earlier one says so** ("it goes after your earlier change"), instead of blaming Gmail; an agent hears that a waiting change Gmail refuses later is put back and shown under refused changes; `mail_read` with `mark_read` shows the labels after marking.
- **A thread's messages follow every change to it.** Archiving, trashing, labelling or undoing on a whole thread changed only the thread here, not its messages; a later change worked out from the messages (marking read what was shown, Gmail's own label news) could then bring the old labels back: a trash undone before Gmail saw it could leave the thread in the bin here for good. Every whole-thread change and put-back now changes its messages too, as it does at Gmail.
- **Searching a WhatsApp name finds the messages that tag that person** also when they aren't in your contacts (by the name they show in chats), and `@Name`, as the tag reads, finds them too.
- **An agent is never told a finished send was given up on.** A tool call that finished could, by chance, come back as "took longer than … and was given up on" (its own end and the time limit raced), which could make an agent send again; the answer now always wins.
- **A mail change that fails again is retried on time.** One put off to a later try while the queue was busy could wait five minutes instead of its 15 or 30 seconds.
- **Marking read what was shown, with one of those messages deleted on the web,** still marks the others read (Gmail is asked which are left).
- **Search finds WhatsApp messages.** Searching inside a WhatsApp chat, or from the WhatsApp tab, found nothing (it only looked at Google Chat); it finds them now.
- **The digest covers WhatsApp**: "what did I get today" lists unread WhatsApp chats (tags by name; statuses stay with `whatsapp_statuses`).
- **A waiting mark-read touches only what it names.** While a mark-read of the messages shown waits for Gmail, a reply that comes in meanwhile stays unread here too (it was shown read here while Gmail kept it unread, for good); a message it names that Gmail no longer has brings the thread in fresh instead of deleting it here.
- **`narada sync` no longer claims a sync it didn't do.** While the background sync is syncing an account, it says so (and why mail waits, if it does) instead of "synced in 0s"; the background sync takes the screen syncing an account the same way, as a normal turn (it used to wait longer and longer).
- **Mail works again after Gmail's rate limits.** A sync saved its place in Gmail's change feed only when every changed thread had downloaded, so one "Quota exceeded" threw the whole sync away and every retry started over on the same old threads: mail stopped for over a week. Now the changed threads go into a queue and the place moves on at once; downloads go newest first, each one kept as it lands, and a refusal leaves the rest for the next sync (ADR 12).
- **Pacing adapts to Google.** A rate limit halves narada's Gmail rate (once per refusal, for every narada of the account) and rests for Google's minute; ten quiet seconds earn 1 unit a second back. Retries count against the pace too. What you do goes first: catch-up downloads step aside while a change or a send of yours waits for its turn.
- **Mail changes are queued, batched and retried.** Read, unread, archive, star, labels and trash change the local copy at once and go to Gmail through a queue: three threads or more as `batchModify` calls (up to 500 messages per call), halved when Gmail says a batch is too big, one thread at a time when a batch is refused, with retries at 15 s, 30 s, 1, 2, 5, 10, then every 30 minutes. A sync no longer undoes a change still on its way. A refusal for good is undone here and kept with Gmail's reason. A refusal puts the threads back exactly as they were (each change keeps its threads' labels from before) and fetches them again; a refusal of the whole account (403: no permission) fails the change once, not thread by thread; a change waits for any earlier change to the same threads, and undoing a change Gmail never saw drops both. `narada mail queue` lists them (`retry <id>` also sends a waiting one now, `cancel <id>`); `narada status --json` has `catching_up`, `queued_threads`, `refused_changes` and `retrying_sends`, and `--tmux` shows `󰇮 ↓N` while catching up and a red `󰇮 ✗N` for refusals; `narada doctor` mentions them. The screen, the command line and agents' `mail_modify` send many threads as one change.
- **Sends that fail for a passing reason go again by itself** (a timeout, Google's 5xx, a rate limit, no network): back in the outbox, still ◷, at 30 s, 1, 2, 5, 10, 20, 30 minutes, then hourly, up to 8 tries; a refusal fails at once. Each mail carries narada's own Message-ID, looked for in Gmail before a retry, and each chat message a request id, so a send whose answer was lost never goes twice. The HTTP layer no longer repeats a send by itself on a 5xx (it could send twice).
- **The screen says what waits for Gmail.** The line of sections shows, on its right, a yellow catch-up bar (`catching up ▰▰▱▱ 1,064 to go`), `◷ N changes on their way`, `◷ N sends waiting`, when Gmail asked narada to slow down, and a red `! Gmail refused N · :queue` (shorter on a narrow screen; the places and sections are never pushed off). Mail keys answer at once; when Gmail is busy the toast turns yellow ("· Gmail is busy, it goes by itself"). A passing sync failure is yellow news, not a red error. `:queue` lists waiting and refused changes (`R` sends now, `x` cancels after `y`). A send that will go again shows `◷ not sent yet · again 13:40` in Sent (`R` tries now), and "sent" is said only for a send that went.
- **A passing failure is a wait, not an error.** When Gmail slows narada down or the network is gone, the account's mail *waits* (`mail_waiting` in `narada status --json`, yellow on the screen, a warning in `narada doctor`); `errors` and the red bar are only for what needs you. `narada sync` says so and exits 0. A send whose sign-in expired waits for you to sign in again (and goes the moment you do), and so do mail changes. A thread that keeps failing to download is set aside and listed, not dropped (`narada mail queue refetch`).
- **Signing in again keeps the account as it was** (its address, mail-only stays mail-only), and every running narada (the daemon too) picks up the new sign-in without a restart. An expired or revoked sign-in is named as such everywhere ("run narada auth add work"), never retried as if it would pass.
- **The daemon syncs mail and chat side by side**, so a long mail catch-up never holds up chat; after a network or Google hiccup it looks again within 2 minutes, not 15. Chat keeps its own error apart from mail's.
- **Agents and the command line are told plainly**: `mail_send` and `narada mail send` say "not sent yet … it goes by itself; don't send it again" for a send that will retry; `mail_modify` and `narada mail archive` (and the rest) report a refusal as an error with the number of threads and exit 1; `narada sync` says how many older threads are still to come and flushes waiting changes when no daemon runs; `narada mail --help` works.
- Big attachments: no 60-second limit on a whole request any more (a 25 MB upload on a slow link goes); a forwarded mail's attachments download when it is sent, not while the screen waits; long subjects in Indian scripts and odd attachment names make valid mail headers.
- The approval popup opens the same narada home as the agent that asked (`NARADA_HOME`).
- Config: nonsense `mail_interval`, `chat_interval`, `max_threads` or `initial_days` fall back to the defaults.
- **Hardened by edge-case testing** (tests in internal/app/*_edge_test.go): two naradas delivering at once can no longer send a mail twice (a claim takes only a send that is due now, and works from the row as it is now); cancelling a send an earlier try may have delivered checks Sent first; one thread Gmail won't give no longer holds up the rest of a catch-up, nor the older-mail download; threads a saved search finds wait behind new mail; an undo is dropped together with its change only when it truly puts things back; a refused change puts back only the labels it touched and keeps later changes on screen; a batch never misses messages that came since the last sync; a change being worked keeps its claim with a heartbeat; new mail during a first, slowed-down sync is announced; and an upgrade from v0.14's database (a real one, in testdata) migrates cleanly.
- **Found by end-to-end testing** (a daemon, screens, the CLI and an agent at once, killed and faulted): work a killed narada left half-done (a send, a mail change) is taken over by itself once its claim goes stale, not only when something else wakes narada; `narada mail send` never reports a send still on its way as failed ("not confirmed yet … don't send it again", exit 0); a send waiting for a sign-in counts as waiting everywhere and the CLI and agents hear so at once; label changes in Gmail's feed (yours from any device, narada's own) are applied straight to the local copy instead of downloading those threads again; `narada auth add` returns at once when the background sync runs (else after the newest mail); `narada status --json` says when Gmail asked narada to slow down; a try that may have reached Gmail says "wasn't confirmed", not "didn't go"; `narada doctor` under `NARADA_HOME` checks that home's daemon and lists sends stuck or waiting for a sign-in; a thread still downloading can be changed; the footer drops whole key hints instead of cutting them; Sent redraws on its own only while a send counts down.
- **The local copy never goes back in time.** Each thread keeps its version in Gmail (its history id; schema v21): a download that started before a newer change was applied (a refetch, the fetch after a send) is dropped instead of overwriting it, and a change-feed record older than the copy isn't applied again. A thread that lost messages is replaced whatever its version. Two naradas hearing "too fast" together halve the pace once (the shared pace file is locked while it changes).
- **"Did it go?" is remembered per send.** A send records when any try may have reached Google, and later tries don't wipe that out: cancel then checks Sent (or says it couldn't), and a manual retry keeps checking. The Message-ID is set before anything that can fail, so an early hiccup never makes a mail look "tried without an id". A send interrupted by a narada that only looked dead goes again after two minutes, so a send that still went is seen first. Cancelling in Sent (`z`, `u`) runs in the background and says what really happened. When Google signed narada out, every screen and command says so and what to run, and the old "signed out" clears as soon as you sign in.
- `NARADA_DEBUG_HTTP=1` also prints the body of every error answer.
- Website: pranali joins the family list in the footer; the site builder passes ruff.

## v0.14.0 -- 2026-11-27

- **The outbox no longer ticks.** The daemon, every screen and every in-process `narada mcp` ran the outbox once a second; now only the daemon delivers, woken when something is queued (an outbox row, an approval, a reschedule, WhatsApp receipts, reactions, actions or downloads: in the same process directly, from another narada through the daemon's socket) and by one timer for the next scheduled send. The screen and `narada mcp --in-process` deliver only when no daemon runs, or WhatsApp's while they hold it. The daemon's sync loop also sleeps until the next sync is due instead of waking every second. An idle test daemon (fake Google, no WhatsApp) went from about 7 wake-ups a second to about 1, most of it its syncs.
- **`~/.local/state/narada/counts.json`**: the unread counts as `narada status --json` prints them, rewritten only when they change, so a status bar can watch one small file instead of the database (which WhatsApp and the syncs change many times a minute).
- **Agents reach the daemon through pranali, and the socket belongs to systemd.** `narada mcp` now execs `pranali narada --fallback narada mcp --in-process` when [pranali](https://github.com/Theyashsawarkar/pranali) (one small pipe for every tool) is on PATH, and serves the tools itself otherwise; the unreleased `narada-pipe` helper is gone again (ADR 11). The daemon speaks pranali's hello (`{"pranali":1,...}` answered `{"pranali":1,"ok":true}`), uses its tmux, display, PATH and folder for approvals, links and relative attachment paths, and still accepts the old `narada_pipe` line for one release so pipes in open sessions keep working. `narada service install` also writes and enables `narada-mcp.socket` (shipped in `systemd/`, installed by `make install`): systemd holds the socket, so connections wait during a restart, and narada.service takes it (`Sockets=`, `TimeoutStopSec=30`). On SIGTERM the daemon stops accepting, lets running calls finish for up to 20 s (a call arriving meanwhile gets -32002 "not run, retry it"), then exits, instead of cutting every session. Answers still owed after an agent half-closes go out for up to 10 s. Every tool call has a time limit. Without `XDG_RUNTIME_DIR` the socket is `~/.local/state/narada/run/mcp.sock` (checked: a 0700 folder of yours), never `/tmp`, and the daemon never removes a socket it didn't bind. `narada doctor` checks the socket and pranali.
- **Agents share the daemon instead of each starting a narada.** `narada daemon` serves the MCP tools on `$XDG_RUNTIME_DIR/narada/mcp.sock` (0600, one session per connection), and `narada mcp` becomes a pipe to it (pranali, above): about 4 MB a Claude session instead of about 30 MB, with nothing to change in `claude mcp add`. Approvals still pop up in the agent's tmux pane, and the agent's name still shows on them. With no daemon, `narada mcp` serves the tools itself as before (and says so on stderr); `narada mcp --in-process` asks for that (ADR 10, ADR 11).
- The website, closer to Vayu's own: the tool's screenshot blurred behind the page, a centred hero with the logo and the verse, the page you're on as the white pill, glass "On this page" and footer panels, releases as cards. No glow behind the logo, no coloured line beside the verse.
- The website has Vayu's Spatial look: graphite glass, a floating navigation bar, near-white for links and the main button, and the tool's own colour only as its signature (the logo's glow, the shloka's line, the release dots). No more all-caps labels.

## v0.13.0 -- 2026-11-17

- **A document sent with words shows the words.** WhatsApp keeps a
  document's caption on its file line (`📎 report.pdf: please review…`),
  and the chat drew that whole line as the file's name, cut short, so the
  start of the message was lost and only its later paragraphs showed. The
  words are the message again; the file shows as itself.
- **Long messages fold.** A message longer than 8 lines shows its first 6,
  its attachments and "⋯ N more lines · za opens". `za` opens or folds the
  picked message (none picked: every one), `zo` / `zc` open or close it,
  `zR` / `zM` open or fold every long message in the chat.

## v0.12.0 -- 2026-11-09

- **Your messages follow WhatsApp's layout:** each bubble ends at the right edge, no "You" line above them, the time in every bubble.

- **`dj`, `d3j`, `dG`, VISUAL's `d` and `:'<,'>trash` trash every thread they asked about.** The question named them all, but `y` dropped the picks before trashing, so only the thread under the cursor went.
- **Hints name today's keys.** A few still named keys that moved: a video said `v plays it` (`v` is VISUAL now: `gf`), a scheduled send `t moves` (`Space e t`), an agent's waiting mail `(A)` (`A` asks Claude to write now: `Space x x`), the older-mail line `+ / -` (`Space r + / -`), Drive files `(b)` (`Space o b`), and WhatsApp's `X again`, `I shows`, `B again` (`Space e d`, `Space c i`, `Space m b`). A test keeps them honest.
- **`y` only answers the question it was asked.** `dd`'s (and `d{motion}`'s, `Space m b`'s) question remembered only the action, so if a sync, a new message in a long chat or a click moved what's under the cursor before you pressed `y`, `y` trashed or deleted something else (0.11.1's `dd` checked it was the same message). Now `y` does nothing when the target changed, and says so.
- **Looking at statuses sends no presence either:** no "online", no "typing" and no watching the poster while a status is open, so nobody learns you were there.
- **Viewing a status never tells its poster.** Listing, opening, picking or playing a status (`v`), and even `Space m r` on it, sends no "seen" to WhatsApp: a status read receipt is never queued, an old queued one is dropped unsent, and the WhatsApp client refuses one for `status@broadcast`. The status pane says so ("they won't see that you viewed it"). `Space m r` on a status also no longer showed a red "not found".
- **The leader reads `Space` in every hint** (the bar, the Space menu, the website's demo): `␣`, which many fonts draw like `_`, is gone. The status pane's hint names today's keys (`r` replies, `Space i e` reacts).
- **The keys every Vayu tool shares** ([ADR 9](docs/adr/0009-the-shared-space-grammar.md)). The keys are data now (`internal/tui/keymap.go`), run by [vyākaraṇa](https://github.com/Theyashsawarkar/vyakarana)'s engine, and the same table makes `?`, the Space menu, the palette, `/`'s actions, the README's key tables and Vayu's keybinding search.
  - **Counts**: `5j`, `5G` (the fifth), `3gt` (WhatsApp). Digits are counts now, not places.
  - **Moving like Vim**: `H` / `L` the places, `]]` / `[[` (and `Tab`) the sections, `Ctrl+j` / `Ctrl+k` scroll what's open 3 lines (`scroll_lines` in config.toml), `Ctrl+f` / `Ctrl+b` a page, `Ctrl+e` / `Ctrl+y` a line, `J` / `K` the next / previous message (mail: thread), `zz` / `zt` / `zb` put the picked message in the middle / at the top / bottom, `gd` (or `%`) jumps to what a reply quotes, `gi` back into the message box.
  - **Vim's verbs**: `o` a new mail or message, `O` a new conversation, `e` archives (`u` undoes it; also `Space m a`), `dd` trashes mail or deletes a picked message, **asking first, and only `y` says yes** (Enter doesn't), `~` toggles read, `p` pastes the clipboard into the message box, `zM` / `zR` fold / unfold the thread. VISUAL: `d` trashes (asks), `e` archives, `~` toggles read.
  - **Space, in the shared groups**: `t` tabs (`Space t m/c/w/a`), `y` copy, `f` find (`f f`, `f h` here only, `f u` unread), `r` refresh (`r r` sync, `r o` older mail), `a` add (`a n`, `a c`, `a f` a file, `a g` save a search), `d` delete (`d d`, `d s` a saved section, asks), `e` edit (`e e` a message, `e r` rename, `e t` a scheduled send, `e d` disappearing), `o` open (`o f`, `o l`, `o b`), `g` go to (`g i`, `g u`, `g S`, `g l`, `g t`, `g r`, `g a` account), `m` mark (`m s` star, `m l` label, `m p` pin, `m r` / `m u` read / unread, `m R` everything read, `m z` mute, `m b` block, asks), `k` Claude (`k k` ask, `k s` summary, `k d` write a reply, also `A`, `k t` digest), `,` settings (`, l` / `, L` link WhatsApp); narada's own: `c` this chat (`c i` info, `c v` vote), `i` this message (`i f` forward, `i e` react, `i p` reply privately, `i R` send again), `w` window, `x` the AI requests. **`Space Space` is the palette**: every action here, searched as you type. In the Space menu, groups show as `+name`; `Backspace` goes up a level.
  - **Moved, and they say so** (for one release): `c`→`o`, `f`→`Space i f`, `M`→`Space m u` (or `~`), `t`→`Space e t`, `U`→`Space a f`, `b`→`Space o b`, `W`→`Space a g`, `X`→`Space d s` (WhatsApp: `Space e d`), `Z`→`Space m z`, `I`→`Space c i`, `B`→`Space m b`, `P`→`Space c v`, `E`→`Space e e` (mail: `za`), `D` / `S` / `T` / `@`→`Space k d` / `k s` / `k t` / `k k`, `Y`→`Space y l`, `Q`→`zq`, `+` / `-`→`Space r +` / `Space r -`, `Alt+r`→`Space m R`, `Ctrl+x`→`V`, the old `Space m/c/w/a`→`Space t m/c/w/a`, `Space Space` (next unread)→`n`. On WhatsApp, `L` / `P` (link) are `Space , l` / `Space , L`; `dd` no longer archives (`e` does).
  - **Taken by Vim's own meaning** (`:news` lists them): `m{a-z}` sets a mark (mark read is `Space m r` or `~`), `*` / `#` step through one sender's messages (star is `Space m s`, trash `dd`), `x` trashes like `dd`, asking first (picking is `v`).
  - **A command bar in the middle of the screen (`:`)**: the line you type with the rest of the best match in grey (`→` or `Ctrl+e` takes it), up to eight suggestions, fuzzy on the names (`Tab` / `Ctrl+n` / `Ctrl+j` and back with `Shift+Tab` / `Ctrl+p` / `Ctrl+k`), and their arguments completed: `:label`, `:account`, `:go`, `:chat`, `:later`, `:react`, `:mute`, `:set`, `:map`, `:help`. Every action is a command by its name (`:go.inbox`), a count goes in front (`:3archive`), and from VISUAL it starts with the range (`:'<,'>read`). `↑` / `↓` walk the history, kept in `~/.local/state/narada/commands`; `Ctrl+r` searches it. `:set` (`scroll_lines=5`, `quoted`, `compact`, `zoom`, `preview`, `images`, `no…` off) and `:map gh go.inbox` last the session; `[keys.normal]` in config.toml keeps your keys (Vim's notation: `"<C-j>" = "scroll.down"`). `:news` shows what moved, as the screen does once after an update.
  - **Vim's verbs, phase two**: `d` with a motion (`dj`, `d3j` or `3dj`, `dk`, `dG`, `dgg`) trashes the threads it spans behind one question; `.` repeats the last change on the item you're on; `u` / `Ctrl+r` walk a stack of changes and their inverses (a send is never redone: `u` only cancels it inside its undo window); `gv` picks the last range again; marks `m{a-z}` / `'{a-z}`, kept in the database across runs; a jump list (`Ctrl+o` or `[j` back, `]j` forward) over opens, `gg`, `G` and marks; `Space f h` with something open searches inside it, `n` / `N` step through the matches and `Esc` stops; `*` / `#` the next / previous message from the picked message's sender; `zo` / `zc` open / close the thread's messages.
  - **The message box speaks Vim** (phase 6): `Esc` while writing goes to the box's own NORMAL, your text and cursor kept: `h l w b e 0 ^ $`, `j k gg G`, `x dw dd D cw ciw C`, `u` / `Ctrl+r`, `p` (the copied text), `i a I A o` to type again; `Enter` still sends; a second `Esc` (or `q`) leaves the box, the text kept as before. `Space e e` there, or `Ctrl+x Ctrl+e` while typing, edits the message in `$EDITOR`. The compose screen's body has the same keys (its `Esc` from there is the screen's own: once warns, twice discards; `Ctrl+s` sends). `message_box_vim = false` in config.toml turns it off. `Ctrl+g` (polish), `A` (Claude writes it), `Ctrl+j` (a new line) and `Ctrl+k` (delete to the end) keep their meaning while typing.
  - **Toggles under `Space u`**: `u f` what's open across the whole width, `u p` the list without the preview, `u c` a compact list, `u i` pictures inline (with `u q` quoted text and `u z` folds).
  - **Keys typed fast** (or sent by tmux) arrive as one message; narada takes them one at a time, so `dd` typed quickly asks as it should, and `ihello` starts writing "hello".
  - The review screen's `n` (discard what you wrote) takes `n` twice, so a stray key keeps it; `-` takes the last file off (`+` adds it back).
- **Only the keys on the key sheet act.** Any key the Vim layer didn't know used to fall through to the old single-letter actions, none of them documented: `x` picked a row, `s` searched, `Q` folded the quoted text, `D` / `S` / `T` asked Claude, `Ctrl+x` picked everything. They now do nothing (a letter says so). `e` archives at once, as before, and is on the key sheet now (`u` undoes it).
- **A message you send shows once and stays put.** It appears the moment
  you press Enter with ◷, then the same bubble gets ✓ (✓✓, blue) as it goes
  out. Before, it showed twice while sending (in the chat and again as a
  "sending…" block below), then both vanished and one came back, sometimes
  in a new place. The swap is now one step that keeps its time. Google Chat
  messages you send get a ✓ too.
- **Rounded key caps everywhere**: the keys in the bar, the `Tab` hint, the
  approval and search keys, and the WhatsApp linking code had square ends.
- **Claude writes your reply: `A`** in any chat, WhatsApp chat or mail (or
  `Space k d`). A pink box shows what Claude will read (the last 30 messages,
  `Tab` for 200; or the thread, `Tab` adds your sent mail for tone) and four
  quick asks (`1`-`4`); type what you want to say or just press Enter. It
  writes in your voice, in the language and script you use with that
  person. Then `y` uses the draft (it goes out like anything you type,
  through the undo window), `e` lets you finish it, `c` asks for changes and
  keeps every version (`←` / `→`), `n` throws it away. It replaces `D`
  (which now says it moved to `Space k d`) and works in chat, not only mail. The context goes to
  it as untrusted data, and it gets no tools.
- **`Ctrl+g` polishes what you typed** in a chat message: spelling, grammar
  and punctuation, your words and language kept; `n` gives yours back.
- **Try it in your browser**: the website has the screen running on made-up
  data (`try.html`), with every key, Claude's drafts, and the corners
  (offline, not linked, failed sends, 80 columns…).
- **The list fills the pane**: rows are drawn to the bottom (the last may be
  cut off) instead of leaving up to seven empty rows.
- **A rule between the list and what's open**, so the two never run together.
- **A run of messages sits together**: no blank line between bubbles from the
  same sender; a run now breaks after five minutes (was ten). The "new" line
  is peach (look here) instead of red.
- **The list says what needs you**: `typing…` in green, an unsent draft in
  peach, and a green dot after the name of whoever is online.
- **`A` with nothing open** still goes to what agents are waiting on.
- **Bubbles are back** in Chat and WhatsApp: each message in a rounded bubble,
  theirs on the left, yours on the right in the accent colour, the time and
  ticks inside at the bottom right; the picked one has a heavy frame. A blank
  line separates one bubble from the next.
- **More room**: a blank row under the places and under the section strip, and a
  blank row above and below every row of the mail, chat and WhatsApp lists.
- **Only `/` opens the search.** `Ctrl+k` no longer does (it's kept for scrolling).
- **Online, right after the name**: a WhatsApp chat's header says `● online`,
  `○ last seen …` or `○ offline` (or who's typing) after the person's name. The
  demo shows Amma online and Ravi last seen three hours ago.

## v0.11.1 -- 2026-11-07

A careful pass over every place, mode and key of the new screen, and fixes for
what it found (two serious, fourteen major, about twenty small):

- **No key but `y` sends an agent's message.** On an AI request `Y`, `Space y`
  and `yy` approved it, `dd` opened the editor and `u` declined it. Now only `y`,
  `e` and `n` answer one (`n` asks first: "n again declines"), and other keys say
  they don't apply.
- **Fixed a crash**: switching to a shorter chat after picking a message in a
  longer one, then pressing a message key (`e`), went out of range.
- **The AI requests are a place** (`4`): every waiting request, mail, Chat and
  WhatsApp in one list, reachable even when empty (with what lands there and how to
  answer). They no longer sit as a section in each place.
- **`Tab` / `Shift+Tab` move between sections**, as tabs do anywhere (`[`/`]` still
  do); places are `1`–`4`, `gt`/`gT`, `Alt+m/c/w`.
- **The mouse works**: click a place, a section, a row (again to open it) or a
  message; the wheel scrolls.
- **Opening a chat no longer picks a message**: read it, `i` writes, `j`/`k` pick.
  A key for one message (`e`, `E`, `f`, `*`, `R`, `yy`) acts on the latest when none
  is picked, so `e` reacts rather than archiving the chat. Esc goes back a step.
- **Esc keeps what you were writing**, for each chat, with the reply and files.
- **Your messages end at the right edge**, as in any chat app.
- **Status lists people**: a row for each with how many updates; the box no longer
  offers to write there, and `r` / `e` answer the latest.
- `/` lists results first and actions after, matched on word starts ("arch" no
  longer finds "search"), each with its own key, only those that work here.
- Small terminals show the message box while you write, and the request card in the
  AI requests. The current section stays visible in a narrow strip.
- The key sheet shows the Space and writing keys; its footer is right; a very short
  terminal no longer crashes it. A pending two-key command shows on the bar with
  what can follow (`g…  gg gt gf gx`); Esc drops it quietly.
- `yy` copies the message, `Y` the link, and the toast says which; VISUAL `y` copies
  subjects or chat names. VISUAL `dd` from habit no longer leaves a stray `d`; `gg`
  and `G` grow the range. `:` keeps a full history (↑ ↓).
- `R` in a chat list says how to reply privately instead of syncing; `#` on a
  message says what it does; `Space N` from Mail opens a proper Chat; keys that do
  nothing where you are say so instead of nothing; plain icons without a Nerd Font.

## v0.11.0 -- 2026-11-07

- **A new screen.** The places sit in a top bar (Mail, Chat, WhatsApp, the AI
  requests), each in its colour with its count, and you on the right, by name; the
  place's sections are one strip under it. Lists are rows with a bar in the place's
  colour on the picked one; messages hang off a bar in the sender's colour, yours
  indented in mauve with your ticks; mail is a thread of messages under their senders.
  Every colour comes from varna's theme, every one of them (teal, sky, pink, mauve,
  lavender…), and each means something. Below 100 columns the list and what's open
  take turns.
- **Keys work like Vim's** (ADR 8): `i` writes, `Esc` back to NORMAL, `v` picks a
  range, `:` runs a command (`:archive`, `:mute`, `:account`, Tab completes), and
  **Space is the leader**: wait after it and a menu shows everything else. What moved:
  `g`→`gg`, `e` (archive)→`dd`, `d` (trash)→`#`, `z` (undo)→`u`, `h`/`l`
  (sections)→`[`/`]`, `[`/`]` (chats)→`Ctrl+p`/`Ctrl+n`, `1`/`2` (focus)→`h`/`l`
  (`1`–`4` are the places), `x`/`Ctrl+x`→`v`/`V`, `v`/`V` (files)→`gf`/`gF`,
  `o`→`gx` (`o` stays), `E`/`Q` (folds)→`za`/`zq`, `y`→`yy` (message) and `Y`
  (link), `a` (reply all)→`R`, `R` (sync)→`Space r`, `u` (account)→`Space x`,
  `n` (rename)→`Space R`, `N` (new chat)→`Space N`, `A`→`4`. `n`/`N` jump to the
  next / previous unread, `Space Space` opens it.
- **`/` finds anything**: actions with their keys (type `archive` and Enter
  archives), chats, people, messages and mail, everywhere; `Space /` only here.
- **Hindi, Marathi and other Indian scripts no longer break the screen** in tmux under
  kitty: rows stay in line, frames stay closed, no stray characters. narada lays
  rows out by the terminal's count and splits joined consonants with a ZWNJ when it
  draws them; Vayu's tmux.conf gives vowel signs no cell (Troubleshooting).
- **WhatsApp statuses show, and you can answer them.** Every reconnect deleted them
  (a leftover from before statuses were shown), and the phone's history of them was
  skipped. The Status section lists them by person, yours first; `r` on one replies
  and `e` sends a quick reaction, both as a message to whoever posted it, quoting the
  status, as WhatsApp does, never to everyone. From the shell: `whatsapp status reply
  <id> <text>` and `status react <id> <emoji>`; agents: `whatsapp_statuses` and
  `whatsapp_send` with `reply_to`. `~/.local/state/narada/whatsapp.log` says why a
  status was dropped.
- **Google Chat formatting both ways**: what you send keeps its line breaks, `•` and
  `- ` lines are bullets and `*this*` is bold, as in Chat's own box (narada sends
  Markdown and says so); what comes back shows its bullets, bold, italics, code and
  quotes, and editing or copying a message keeps them. Recent chats are fetched again
  once to fill this in.
- **You, by name**: the top bar shows your WhatsApp profile name or your Google name,
  your number or address only when there's nothing else.
- Mentions are pink, links sky blue, files yellow: everywhere the same.

- **WhatsApp takes big files**: up to 2 GB a file, as WhatsApp itself does (an app
  build of 90 MB goes), from the screen, `whatsapp send --attach` and agents. Mail
  and Google Chat keep their 25 MB limit, and the file picker's warning says which
  limit applies.
- `whatsapp_send` tells agents plainly that it takes files (`attachments`, up to 2 GB
  each) and that they attach only files you asked for. An agent that still sees a
  text-only `whatsapp_send` is talking to an old `narada mcp` (or `sandesh mcp`) left
  running: restart that agent session.
- **Voice notes on WhatsApp**: `Ctrl+r` while typing records one from the microphone
  (`Ctrl+r` again adds it, `Enter` sends it, `Esc` drops it); `whatsapp send --voice
  FILE` sends an audio file as one. Needs `ffmpeg`, which also turns other audio into
  the Ogg Opus WhatsApp plays.
- **Download WhatsApp files from the command line and agents**: `narada whatsapp save
  MESSAGE [N|all]`, and `attachment_save` takes WhatsApp message ids. `whatsapp read`
  (and the `whatsapp_read` tool) list each message's files and ids. When the daemon
  holds WhatsApp, it downloads the file and the command waits for it, instead of
  failing with "try again". Big files stream to disk both ways (sending and saving),
  and a long download no longer holds up sends.
- **Edit, delete, forward and reply privately on WhatsApp**: `E` on your message edits
  it (within 15 minutes), `dd` twice deletes it for everyone, or someone else's for you
  (here only); `f` forwards the picked message, photo or file and all, marked
  forwarded; `R` on a group message answers its sender privately, quoting it. From
  the shell: `whatsapp edit|delete [--for-me]|forward`, and `whatsapp send
  --reply-to`. Agents can forward (`whatsapp_send` with `forward`), behind your
  approval. Edits and deletions go through the outbox like sends (ADR 7), so an
  agent's wait for you and each counts against `whatsapp_per_hour`. Forwarded messages
  you receive say so.
- **Archive, pin, mute, mark unread, star and block on WhatsApp**, synced with your
  phone both ways: `dd` archives a chat (into a new Archived section), `p` pins it on
  your phone too, `M` marks it unread there too, `Z` mutes it (8 hours, a week,
  always; muted chats don't notify), `B B` blocks, `*` stars a message. From the
  shell: `whatsapp archive|unarchive|pin|unpin|unread|mute [--for]|unmute|block|
  unblock|star|unstar|starred`, and `whatsapp list --archived`.
- **Typing and online on WhatsApp**: an open chat says when they're typing or
  recording, online, or last seen; they see you typing. Only while you have a chat
  open, as WhatsApp Web, so your phone keeps its notifications otherwise.
- **WhatsApp groups**: `narada whatsapp group new|info|rename|about|add|remove|promote|
  demote|link [--reset]|join|leave`. In the screen `Space R` renames a group for everyone
  and `I` shows its people, admins and description. A group you leave moves to
  Archived.
- **WhatsApp polls**: polls show their options and a live tally (yours marked ●);
  `P` on a poll votes; `Ctrl+p` while typing sends the question and the options
  under it as a poll. `whatsapp poll <to> <question> <options...> [--multi]` and
  `whatsapp vote <poll> <option>...`; agents can ask one (`whatsapp_send` with
  `poll_options`), behind your approval.
- **Share a place or a contact card on WhatsApp**: `whatsapp send --location LAT,LON
  [--place NAME]` and `--contact WHO`, and `whatsapp_send` with `location` or `contact`.
  Contact cards you receive show their numbers.
- **Disappearing messages on WhatsApp**: `X` in a chat, `whatsapp disappear <chat>
  24h|7d|90d|off`. An open chat shows the timer, what you send from narada carries
  it, and a change made by anyone shows as a line in the chat.
- **WhatsApp status**: a Status section shows people's updates from the last day, and
  `whatsapp status` lists them, without telling them you looked. `whatsapp status post
  [text] [--attach FILE]` posts yours; agents can't, and a plain send can't reach the
  status chat.
- **Pin a WhatsApp message** in its chat for everyone: `p` on a picked message (a
  week), `whatsapp pin-message <message> [--for 24h|7d|30d]`, `unpin-message`. Pinned
  messages show 📌. A `.webp` now goes as a sticker, not a photo.
- An agent's forward, poll, vote, place, contact or pin can't be changed in the
  approval: approve it as it is, or decline it. Edit still works on its text messages.
- **A big WhatsApp file no longer shows as failed while it uploads.** Every narada
  process marked a send stuck after a minute, so a long upload read `failed`
  ("interrupted") until it finished, and retrying then would send it twice. A WhatsApp
  file now gets two hours.
- **`whatsapp send --attach` no longer drops text piped on stdin**: `narada whatsapp
  send X --attach f < msg.txt` sent the file with no caption, silently. The text now
  becomes the first file's caption, as the help says. An empty stdin sends the file
  alone, and a pipe that stays silent for 2 seconds does too, with a warning.
- `whatsapp save` and `attachment_save` say so at once when no narada is online to
  download a file, rather than waiting.
- After upgrading, restart the background service (`systemctl --user restart narada`) and any
  agent running `narada mcp`: edits, deletions, forwards, polls and the like wait for
  a narada that understands them.
- These go through a queue that the narada holding WhatsApp works off (ADR 7), so they
  work beside the daemon.

## v0.10.0 -- 2026-11-05

- **Tag people on WhatsApp by name**: type `@` and pick from a group's members and
  whoever has written there; typing narrows the list (name or number), `Enter` or
  `Tab` tags them, `Esc` leaves the `@` as you typed it. WhatsApp still gets their
  number underneath, so the tag notifies them.
- **Tags show as names**, in chats, the chat list, replies and the outbox: the name
  you saved, else the name they gave themselves, and their number only when neither
  is known. Group members are now kept, so names can be found for people who haven't
  written yet.

## v0.9.0 -- 2026-11-05

- **React on WhatsApp**: `e` on a picked message. One reaction each, as on the phone:
  another replaces yours, and picking yours again takes it back. Other people's
  reactions now show under their messages too. Yours shows at once and waits for the
  process holding the connection, retrying if it fails.
- **You can see which message you're on**: the picked message in a chat or on WhatsApp has a heavy rounded frame in the accent colour and a `▶` beside it, and the picked item in a list has the same frame.
- Every corner is rounded, on the website's callouts too.
- **Scheduled and queued mail shows as it will arrive**: its tables and formatting,
  not flattened text.

## v0.8.0 -- 2026-11-03

- **Your chat message shows the moment you send it**, in Google Chat and WhatsApp:
  `◷` while it's on its way, `✗ not sent` if it fails. Deleting one that hasn't
  gone yet stops it.
- **WhatsApp read receipts always arrive.** Only the process holding the connection
  can send them, so marking a chat read from the screen or a command could lose
  them. They now wait in a queue for that process (a week at most) and retry if
  they fail. Answering a chat marks it read, as on the phone.
- A logo and a shloka at the top of the README and the website: every Vayu tool has them now.

## v0.7.0 -- 2026-11-03

- **The approval screen says more about where a send goes**, as the approved
  design shows it:
  - a WhatsApp group's size ("a group of 14 people"), who's tagged by name
    ("tags Dana Reyes", and `@Dana Reyes` in the message, as WhatsApp shows
    it), your number, and the last two messages in the chat;
  - a Google Chat space's size, and the thread a reply goes into, with its
    replies;
  - after you edit, a "Your edit" summary (lines added and removed), and the
    next send in the queue ("3 of 3 · Mail to Priya Nair").
- Clearer answers: "Edit first" (after an edit, "Edit again"), "Decide
  later", and a `j/k scroll` hint. After you answer, the screen says what
  happened to which send ("The mail to Priya Nair goes in 10s."), how to stop
  it, and whether the next one opens or the popup closes.
- Group sizes come from WhatsApp when narada connects (one call for all your
  groups, again when people join or leave), space sizes from Google Chat's
  space list; until then the screen says what it knows.

## v0.6.2 -- 2026-11-03

- The approval screen's labels are only what's at stake: why narada asks (your
  send_policy) moved to the details. Labels and answers sit evenly apart.

## v0.6.1 -- 2026-11-03

- **Files on WhatsApp from agents and the command line.** `whatsapp_send`
  takes `attachments` (photos, videos, PDFs and other documents; each its own
  message, the text the first one's caption; text may be empty), and
  `narada whatsapp send` takes `--attach FILE` (repeatable). Only the screen
  could send them before, so agents fell back to Google Chat.
- Fixed: a document sent on WhatsApp arrived named after narada's private copy
  (`0-report.pdf`). It now keeps your file's name.

## v0.6.0 -- 2026-11-02

- **A new approval screen.** One sentence says who wants to send what to
  whom, then your own words, then labels for what you mustn't miss: people
  outside your company (from your account's domain), a WhatsApp group, who's
  tagged, attachments. Details on the left, the message on the right exactly
  as it will arrive (an HTML mail's tables included). The border turns orange
  when it reaches past your company. Small terminals stack the panes.
- **After you edit**: your changes are marked line by line (`d` hides them),
  `u` undoes the edit, and the action says "Send my version".
- **Harder to answer by accident**: `Enter` no longer approves, and `y` and
  `n` wait a moment after the popup opens, so what you were typing elsewhere
  can't answer it.
- Long recipient lists can be read in full (`J`/`K`), and the screen says so.
- **AI requests**: an agent's sends now queue in their own section of Mail,
  Chat and WhatsApp, each place counting its own ("Mail · 2 AI"). Pick one and
  `y`, `e` or `n` answer it right there, on the same card; `A` goes to them.
  This replaces the banner across the top of the screen.
- **No notifications unless you ask**: `notify = false` (the default) now means
  none at all. Before, it only silenced new mail: an agent's send, its cancel
  button and failed sends still notified. Stop a send in its undo window with
  `z` or `narada outbox cancel`.
- Fixed: the mail list stopped at a few rows with space left below; it counted
  rows for the old card style. It now fills the height.
- Fixed: editing an agent's mail that had an HTML version sent the old HTML
  beside your new text. An edited body now drops the HTML.

## v0.5.1 -- 2026-11-02

- **Tag people on WhatsApp**: an `@` followed by a phone number with its
  country code (`@919800000077`) in a WhatsApp message you or an agent
  send is now a real tag, so that person gets a mention notification in
  the group. Before, it went as plain text.
- **Tables with long cells show as tables**: a table with a header row
  (like a daily status report's Time | Tasks) is drawn as a grid even when
  its cells hold whole sentences; they wrap inside their column, with a rule
  between rows. Before, such a table was taken for page layout and came out
  as loose lines, and a long cell in a drawn table was cut off with "…".

## v0.5.0 -- 2026-11-02

- **Renamed from sandesh to narada** (नारद, the divine messenger who carries word
  between worlds). The command is `narada`, the repository
  github.com/Theyashsawarkar/narada (the old address redirects), the MCP server
  `narada`, the service `narada.service`. The first run moves your folders
  (mail cache, WhatsApp link, settings) and keyring sign-ins to the new name, so
  nothing needs linking or signing in again; `kosha update` moves the install.
- **Quiet by default**: no desktop notification for new mail, chat or WhatsApp
  (`notify = true` brings them back). The tmux capsule still shows what came; a
  send an agent asks for still shows its undo notification.

## v0.4.3 -- 2026-11-02

- **Quieter**: bubbles and the picked list row lose their colour fill: just
  a rounded outline, plain text, and the time dim inside the bubble.

## v0.4.2 -- 2026-11-02

- **Really rounded**: bubbles and the picked list row get rounded borders
  (╭ ╮ ╰ ╯) in their colour; the half-block corners of v0.4.1 were too
  small to read as round.

## v0.4.1 -- 2026-11-02

- **Fixed: sending files on WhatsApp**: `U` said "files isn't on WhatsApp
  yet" (a leftover guard); it sends now, and `v` / `V` open and save
  WhatsApp files. The key bar shows `U send a file`.
- **Rounded**: one-line messages are pills, longer ones rounded blocks; the
  picked list row is rounded too, and keeps its colours (name capsules
  showed as dark blobs on it).
- **Switching places**: `Shift+Tab` goes back (Mail ← Chat ← WhatsApp),
  `Alt+m` / `Alt+c` / `Alt+w` go straight to one.
- **Picking several, marking all read**: `x` picks chats too, `Ctrl+x`
  picks the whole list (again clears), `m` / `M` act on what's picked, and
  `Alt+r` marks everything in the list read.

## v0.4.0 -- 2026-11-02

- **Filled bubbles**: chat and WhatsApp messages are filled blocks, yours
  in the accent colour, with the time and ticks inside; one name per run.
- **One panel for the lists**: mail, chat and WhatsApp rows divided by
  hairlines, the picked one filled in the tab's colour (`list_style`,
  replacing `chat_list`; `chat_list = "cards"` still works).
- **Mail threads fold**: read messages to one line, a long run to one line
  in all.
- **One frame for the message box**: the reply and the files go inside it.
- **A clearer approval**: "Claude Code wants to send a mail to …", the
  reason as a badge, the agent's own `why` (new on `mail_send`, `chat_send`
  and `whatsapp_send`) and `y send in 10s`.

## v0.3.0 -- 2026-11-02

- **Screenshots** in the README and on the website (from `sandesh demo`).
- **Ticks**: ✓ sent, ✓✓ delivered and blue ✓✓ read beside your WhatsApp
  messages, from the phone's receipts and its history.
- **Paste a screenshot**: `Ctrl+v` while typing attaches a copied image;
  files about to go show as small previews above the box.
- **Pictures full size**: `Space` (or `Enter`) on a picked photo or GIF
  fills the screen; `h`/`l` go through the chat's pictures.
- **Compact chat list**: two rows per chat instead of a box, so about twice
  as many fit; `chat_list = "cards"` brings the boxes back.
- **The undo window where you look**: a message counting down to send, or
  waiting for approval, shows under the conversation; `z` cancels the open
  chat's own first.
- **Clearer**: the unread count sits on Unread, not All; the list title says
  "chats"; a one-to-one chat shows the number, not "You, Amma · 2 people";
  the hint under the message box, which repeated the key bar, is gone.

- **Photos, GIFs and files on WhatsApp**: they show in the conversation (on
  kitty as real pictures, in tmux popups too, and GIFs play; elsewhere as
  coloured blocks; the `images` option chooses), and `Ctrl+o` while typing
  or `U` sends them, with the text as the first file's caption.
- **Link WhatsApp from its tab**: `L` shows the QR code, `P` a phone code,
  and a bar follows the sync, with no separate terminal.
- **`send_policy = "trust"` and `ask_first`**: agents send without asking
  unless you told them to ask, after an undo window with a notification
  that can cancel it (ADR 6). The approval screen is redesigned.
- **The chat box grows**: long messages wrap and the box gets taller, and
  Enter sends and keeps you typing. The active tab is a filled pill in its
  own colour.
- **Fixed**: WhatsApp names and mentions showing as numbers; `@` and the AI
  keys not finding `claude` or `sandesh` from a tmux popup.

- **WhatsApp**: `sandesh whatsapp link` links your WhatsApp as a device
  (QR code, or `--phone` for a code to type on the phone), and its chats
  become a third tab (`Tab`: Mail → Chat → WhatsApp) with unread counts in
  `sandesh status` and the tmux segment, notifications, read receipts and
  quoted replies. `sandesh whatsapp list|read|send|unlink` on the command
  line, `whatsapp_chats`, `whatsapp_read` and `whatsapp_send` for agents.
  Every send goes through the outbox; an agent's always waits for you, and
  WhatsApp sends are capped at `whatsapp_per_hour` (30). Without linking,
  `whatsapp send` opens WhatsApp's click-to-chat page with the text typed
  in instead. Linking isn't allowed by WhatsApp's terms
  (see the README's WhatsApp section and ADR 5).

- **HTML mail, for tables and the like**: `mail_send` and `mail_draft` take
  an optional `html` (and `sandesh mail send` an `--html FILE`). It goes
  out beside the plain text as `multipart/alternative`, so mail apps show
  the HTML and the plain text is still there for those that don't; a reply
  quotes the thread in the HTML too. Plain text alone can't make a table
  Gmail shows as one.

## v0.2.0 -- 2026-10-28

- **`--tab chat`**: `sandesh --tab chat` (and `sandesh --popup --tab chat`)
  opens the screen on the chat tab, so a status bar's chat count can open
  chat and its mail count mail.

- **`v` opens files**: an attachment or chat file opens in the app your
  desktop uses for it (kept in ~/Downloads/sandesh); `V` only saves.

- **Take a reaction back**: in the reaction window (`e`), the ones you
  added are marked ✓, and picking one removes it.

- **Jump to the original**: Enter on a picked reply jumps to the message it
  quotes, loading earlier messages until it's there; Enter again follows the
  chain further back, Backspace retraces it.

- **Chat, redone as bubbles** (option A from the mockup): theirs left,
  yours right; quotes, files and numbered links inside the bubble;
  reactions underneath; "(edited)"; a red "new" line where unread starts
  (the chat opens there); who's in the chat on top.
- **Chat list in groups**: pinned (`p`), today, earlier; `@N` badges for
  unread mentions of you.
- **More on a picked message**: `e` reacts (an emoji window), `E` edits
  yours, `d d` deletes yours; `k` past the first message loads 50 earlier
  ones.
- `[` / `]` move between chats without leaving the conversation; `Ctrl+k`
  opens the chat switcher; `Ctrl+o` adds files to the message you're typing.

- **Reply to a specific chat message**: Enter (or 2) on a chat lets j/k pick
  messages; `r` replies to the picked one, quoting it like Google Chat
  (quotedMessageMetadata), with "↩ replying to …" over the message box;
  from the list `r` answers the latest message from someone else. `y`
  copies and `v` saves the picked message.
- **Quoted replies show**: a message that quotes another shows it above
  (`❝ You: …`); recent chats are fetched again once to fill this in.
- No more "reply in a thread" labels: Google reports every space as
  threaded, and replies show inline as quotes, as in the browser.

- **Name a group**: starting a chat with two or more people asks for a name
  (named: a space; unnamed: a group chat), and `n` names an existing group
  chat on Google Chat (it becomes a space, same people and messages).
- **Sign in again without leaving**: when Google wants the newer permission
  (starting chats, naming groups), the window says so and Enter signs in
  again in the browser, then carries on with what you were doing.

- **Start a conversation (`N` in chat)**: pick people (from chat, mail
  contacts and the Workspace directory); sandesh opens the DM you already
  have with them (found on Google, earlier messages fetched) or starts one,
  a group chat for several, and puts you in the message box.
- **Chat search finds people and conversations**: CONVERSATIONS, PEOPLE and
  MESSAGES groups; Enter on a person opens (or starts) your chat with them.
- MCP `chat_send` takes `to` (email addresses) instead of a space.

- **Scheduled tabs**: scheduled mail has its own **Scheduled** section next
  to Sent, and scheduled chat messages a **Scheduled** tab in chat, soonest
  first with their time and counts on the tabs (`t` moves, Enter edits, `z`
  cancels). Sent goes back to mail that went (and what's sending or failed).

- **Send later**: `Ctrl+t` in a mail, `t` on review, `Ctrl+t` while typing a
  chat message: pick a time or type it ("tomorrow 9am", "fri 6pm", "in 2h",
  "3 nov 10:30"). Scheduled sends wait in the outbox and the background
  service sends them on time (on its own loop now, so a slow sync never
  delays one); a send that goes out late because the computer was off says
  so. They're listed on top of Sent (`t` moves, Enter edits, `z` cancels).
  CLI `--at` and `outbox reschedule`; MCP `send_at`.

- **Search no longer freezes the screen**: a one-letter search took ~5 s on a
  real mailbox (the full-text index was queried once per thread); it is now
  one lookup (~20-50 ms), and it runs in the background after a short pause
  in typing, with stale answers dropped and Gmail's search cancelled when
  you type on. Previews are drawn in the background, once.
- **Search where you are**: a mail section searches that section (Today,
  Sent, Inbox...), a chat space searches that space; Tab widens to all mail
  or every chat. Opening a chat result scrolls to the message and marks it.

- **`?` is a window**: every key, grouped in columns in the middle of the
  screen, with a filter as you type.
- **A file picker of its own** (replacing fzf): a window over the screen
  with fuzzy matching and a preview of the highlighted file (text, image
  size or the picture itself with chafa, a PDF's first page with
  pdftotext); Tab picks several; Ctrl+r switches folder, Ctrl+h hidden.
- **Rename a chat (`n`)**: spaces on Google Chat (new `chat.spaces`
  permission; sign in again once), DMs and unnamed groups by a name kept on
  this machine.
- The popup is bigger by default (96% × 94%).

- **Round ends on every filled label**: @mentions in chat, the active tab,
  the mode label, key hints, the send button and the approval banner use
  Nerd Font half circles like the avatars (`nerd_font = false` keeps square).

- **A search window**: `/` (or `s`) opens a floating search over the
  screen. Mail and chat from this machine show as you type, matches
  highlighted, with a preview of the highlighted result; when typing pauses,
  Gmail's own search adds what isn't here yet (☁). Gmail search syntax
  works. Replaces the old local filter and separate server search.
- **Older mail on demand**: no background download by default any more
  (`keep = "none"`; it competed with searches for Gmail's rate limit). `j`
  at the end of a list loads the next 10 older threads of that section;
  `+` / `-` change the batch (10, 25, 50, 100), `older_page` the default.
- **Search results survive a refresh**: they're kept like a section.
- **Rounded everywhere, round avatars**: the selected card keeps rounded
  corners (heavier sides mark it), mail tables have rounded corners, and
  initials sit in round pills (Nerd Font half circles; `nerd_font = false`
  for plain ones).

- **Compose, redone** (from the approved mockup): a new mail gets the whole
  screen; a reply keeps the original on the left (PgUp/PgDn). Recipients are
  pills with initials (←/→ selects, Backspace removes); someone you've never
  written to is marked *first time*. Suggestions highlight the typed letters
  and say why they're there (`wrote 4× · 2d ago`, `wrote you 9×`,
  `directory`). Cc/Bcc hidden until `Ctrl+b`. Your Gmail signature is
  fetched and added (`Ctrl+g` toggles). Drafts are saved on disk every few
  seconds and reopened by the same key. A status line with recipients,
  files, words and buttons; `Ctrl+f` switches the sending account. Tab now
  adds a typed contact and moves on.
- **A Sent section**: who you wrote to, and whether they answered (`↩ Priya
  replied 09:58`, `no reply yet · 2d`); mail in the outbox (sending, waiting
  for approval, failed) on top, `z` cancels, `R` retries a failed send.
- **All your mail, not just 30 days**: after the first sync, older mail is
  downloaded in the background (~150 threads a minute, newest first) until
  the mailbox is complete, with a progress bar in the top bar. `keep`
  limits it (`"1y"`, `"6m"`, `"none"`).

- **A compose screen**: `c`, `r`, `a`, `f` and `D` open a form in the right
  panel instead of a bare file in the editor: From, To, Cc, Bcc as chips,
  Subject, Files and the body, with a reply's quote folded underneath.
  Recipients autocomplete from your contacts (ranked by how often you write
  to them) and from your Google Workspace directory (People API). `Ctrl+s`
  sends, `Ctrl+d` saves a draft, `Ctrl+o` attaches, `Ctrl+e` still takes
  the whole mail to your editor and back; `compose = "editor"` keeps the
  old way. An agent's message is edited here too.

- **Syncs ~10× cheaper**: a sync with nothing new went from 23 Google calls
  (12.6 s) to 2 (1.1 s) on a real account. Lookups that fail (a DM's title, a
  person's name) are remembered and retried every 6 hours instead of on
  every sync; changed spaces are fetched four at a time; cached spaces are
  read in one query. The background service has a soft 128 MB memory cap.
- **Chat read state follows the browser**: a space read on the web or phone
  turns read here too, without waiting for a new message. `M` on a space is
  Chat's own "mark as unread" (it stays unread after a sync, and marks the
  latest message from someone else, even when you wrote last).
- **Forwarding keeps attachments**: they're listed as `Attach: original: …`
  in the editor (delete to drop) and fetched from Gmail when sent.
- File picker (`+`, `U`) starts in the folder you're in; the review screen
  shows each file's name, size and folder, and says when one is missing.
- Fixes: `W` no longer glues the name onto the search (an empty name keeps
  the search); `mail archive` and friends say what they did; the outbox
  names files; `sandesh mcp` exits quietly when its client closes it; the
  setup screen's border no longer shifts on the title line.
- `SANDESH_DEBUG_HTTP=1` logs every Google request with its time.

- **Compose works without $EDITOR**: with no editor set, sandesh used `vi`,
  which many systems don't have, so `c`, `r` and friends failed at once. It
  now picks the first installed of nvim, vim, vi, helix, micro, nano, kak
  and emacs, and says which editor failed and how to set one.

- **Chat sends instantly**: chat messages skip the 10-second undo window
  (`chat_undo_seconds`, default 0; mail keeps `undo_seconds`), appear in the
  conversation as soon as Chat accepts them, and sending always jumps to the
  end of the chat.

- **The tmux popup runs the current sandesh**: tmux's environment often lacks
  `~/.local/bin`, so the plugin fell back to a copy built once in its own
  folder and kept running it after updates. It now looks in `~/.local/bin`
  and `~/go/bin` too, and rebuilds its own copy whenever the code is newer.
- **New chat messages show up**: a conversation scrolled to the bottom stays
  at the bottom when messages arrive, like a chat app; before, they landed
  below the visible part. The space list says "You:" for your own last
  message.

- **Files, both ways**: `v` saves a mail's attachments or a chat's files to
  `~/Downloads/sandesh` (an fzf picker when there are several), `V` saves
  and opens them. Send files with `Attach:` in the mail editor, `+` on the
  review screen, or `U` in a chat space; `--attach` on `mail send` and
  `chat send`; `mail save` / `chat save` download from the shell. Big mails
  (over 4 MB) go through Gmail's upload endpoint. Files are copied privately
  when queued, so what you reviewed is what is sent.
- **Agents and files**: `mail_send`, `mail_draft` and `chat_send` take
  `attachments`; such sends always ask for approval, which lists each file.
  New `attachment_save` tool, confined to the downloads folder.
- Other people's chat messages get a solid bar in their colour.

- **Follows the desktop theme live**: colours come from varna's
  `palette.json` (sandesh's own pick under `tools.sandesh` if the theme has
  one) and change on the running screen when the theme changes; `[colors]`
  in the config still win. `SANDESH_NO_VARNA=1` turns it off.
- **Cleaner borders**: panels and frames use the `border` colour instead of
  one almost the same as the background; the selected card is a heavy
  accent frame instead of a background fill, which looked muddy on
  translucent terminals.
- **No red error when Chat has no app configured**: marking a space read
  works on this machine, and a quiet line says what to set up; messages that
  were cached empty are fetched again.

- **Syncs in the background, not when you open it**: the screen shows the
  local copy at once and leaves syncing to the background service (setup
  now installs it); it syncs by itself only when the service isn't
  running. After a send, an archive or another change it syncs again
  shortly so the copy matches Google. Only one process syncs an account at
  a time.
- **Never hits Gmail's rate limit**: requests are paced (40 quota units a
  second), Google's "slow down" answers are retried with backoff, and a
  first sync cut short resumes instead of starting over. The first sync
  takes the newest 150 threads (`max_threads`); older mail comes through
  search.
- **Real names in chat**: names come from Chat's own messages, sandesh
  finds which member is you from your DMs (no People API needed), DMs are
  named after the other person and groups "Asha, Ravi, Meera +2";
  placeholder "user 1234" names are no longer stored.
- **Chat is compact**: one name line per group, a coloured bar per
  message, no boxes; messages that are only an attachment or a card say so.
- Errors get their own line (Esc hides it) instead of covering the keys,
  and the common Google errors say what to do. Card borders are brighter
  (new `border` colour).

- **A new look**: the mail list is one bordered card per thread with gaps
  between them; the thread view puts each message in its own card with a
  From / To / Date header and renders HTML mail as terminal formatting
  (headings, bold, lists, tables, buttons, numbered links), folding older
  messages and quoted replies (`E`, `Q`, `o` opens a link). Chat reads like
  a conversation: grouped by sender, yours on the right, day separators,
  thread replies and mentions marked; `i` types a message in place.
- **`m` marks read and `M` marks unread** (no more toggle), for the thread
  or every selected one, in mail and chat.
- **Setup asks for the client file's path** (with completion) instead of
  looking in Downloads, copies it into its config, and shows the three
  steps with a progress bar for the first sync.
- **Chat works without the People API**: names fall back to "user 1234"
  instead of the whole chat sync failing.
- The local copy keeps each message's HTML; existing copies refetch once.

- **Setup screen**: opening sandesh (or `prefix e`) with no credentials no
  longer stops with an error. It says what's missing and takes it right
  there: the client file found in `~/Downloads`, a path or pasted JSON, or
  a typed client ID and secret; then the Google sign-in in your browser
  (work account or personal Gmail) and the first sync, straight into the
  inbox. `d` tries the demo instead.

## v0.1.0 -- 2026-10-26

First release.

- **The screen**: Gmail and Google Chat in one keyboard-driven terminal UI,
  laid out like sangam: sections on top (Inbox, Today, Unread, Starred,
  saved Gmail searches; All, Unread, DMs, Spaces for chat), the list on the
  left, the thread or space on the right. Vim keys, `?` for all of them.
- **Write in your editor**: compose, reply, reply all, forward and chat
  messages open `$EDITOR`; a review step shows exactly what goes out, then
  `y` sends, `d` saves a Gmail draft.
- **Undo**: `z` undoes archive, trash, read and star, and cancels a send in
  its 10-second undo window.
- **Background sync** (`sandesh service install`): Gmail's change feed and
  Chat's active spaces into a local SQLite copy with full-text search;
  desktop notifications for new inbox mail, DMs and mentions.
- **MCP server** (`sandesh mcp`) with 11 tools for Claude Code and other
  agents. Agents' sends wait for your approval in a tmux popup, `A` in the
  screen or `sandesh approve`; mail content reaches them marked untrusted;
  `send_policy` sets how much they may send alone.
- **Claude keys in the screen**: `@` ask, `S` summarise, `D` draft a reply,
  `T` today's digest, through `claude -p`.
- **Command line** for everything, with `--json`: `mail`, `chat`,
  `status`, `sync`, `outbox`, `approve`, `auth`, `doctor`, `demo`.
- **tmux plugin**: `prefix e` popup and `#{sandesh_status}` for the status
  line.
