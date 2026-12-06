# 13. What you see is seen: read by what was drawn, changed by message, tags by number

**Status:** Accepted, extends [ADR 12](0012-work-that-survives-gmail-saying-no.md)  
**Date:** 2026-12-07

## Context

A chat that was open on the screen didn't mark a reply as seen until you answered it or went into the chat again, and moving through the list showed mail and chats on the right without them ever counting as read. Marking mail read used Gmail's `threads.modify`, which reaches every message Gmail has in the thread, including a reply that had reached Gmail but not narada yet: that reply arrived already read and was easy to miss.

Doing it right exposed older weak spots. A change to a whole thread (archive, trash, a label, an undo) changed only the thread's row here, not its messages; anything worked out from the messages later (a change that names messages, Gmail's own label news) could bring old labels back, so a trash undone before Gmail saw it could leave a thread in the bin here for good. Gmail's untrash takes a thread out of the bin but doesn't return it to the inbox (Google's documentation says so), while narada and its fake Google assumed it did. WhatsApp tags arrived more and more as WhatsApp's hidden ids, which showed as long numbers.

## Decision

- **What you see is seen.** A mail thread, a Google Chat space or a WhatsApp chat shown on the right for `read_after` (default a second; `"0s"`: only when opened) is marked read and seen, opened or just moved to in the list. Only what you went to counts: a row that comes under the cursor because the list moved (starting up, a reload, an archive, trash, undo or redo, the Unread section dropping what you read) waits for your next key, and the Unread section keeps what was read there listed until you leave it. Only what is drawn counts: a message that arrived after the last draw waits for its own moment on the screen, and a chat scrolled up away from its newest messages isn't seen until you're at its end. Nothing counts under a popup (only NORMAL, the message box, the list filter and the in-conversation search leave the right pane visible), while the terminal has no focus (focus events), or inside tmux when narada's pane isn't the active pane of the active window of an attached session. WhatsApp statuses are never shown as seen.
- **Mark read by message, never by thread.** Marking read what was shown (on the screen, opened, read by an agent or by `narada mail read --mark-read`) names those messages: the change keeps their ids (`mail_actions.messages`, v24) and goes to Gmail as `messages.batchModify` of exactly them. Chats are read up to the newest message shown (`MarkSpaceReadUpTo`): Chat's read time and WhatsApp's receipts stop there.
- **A thread and its messages never disagree.** Every whole-thread change and every put-back changes the thread's messages too, in the same transaction, as Gmail does (`store.setThread`, labels read inside the transaction). A change that names its messages changes only those, and the thread's labels are worked out from its messages (`store.ThreadLabelsFrom`), here, while it waits (laid over a sync's download), and when laid again on a copy that was in flight (`mail_done.messages`, v25).
- **A refused change is put back message by message.** Each message's labels are recorded with the change (`Before`, keys `thread#message`, labels only). A put-back restores, per message, the labels the change touched, only on the messages it named, and only where the message still shows what the change made it; a label another device changed since is left to Gmail's copy, which every put-back fetches again.
- **Untrash means back in the inbox.** An untrash is Gmail's untrash and then the inbox label, for `narada mail untrash`, agents and undoing a trash alike; the fake Google's untrash takes away only TRASH, as Gmail's does.
- **WhatsApp tags are stored as phone numbers** and named when shown: on the screen, `@You` for you; for agents and the CLI, `@the user` / `@you`, with `--json` listing who each number is. A tag that came as a hidden id is repaired once WhatsApp says whose it is. A tag starts the text or follows a space, bracket or quote, so an address or a link isn't one.

## Consequences

- A reply in an open chat is seen a second after it is drawn, without answering; skimming the list at a normal pace reads (and, on WhatsApp, sends blue ticks for) what you stop on for `read_after`.
- A reply that reached Gmail but not narada can't be marked read by anything narada does until it has been shown.
- Undoing the trash of a thread that was archived before brings it back to the inbox, not the archive (documented; restoring the exact labels from before would need an untrash of its own kind).
- While a refused change waited, the sync laid it over other devices' changes to the same labels; the local copy shows theirs again once Gmail's copy comes back (at once when Gmail can be read, else at the next sync).
- Schema v24 adds `mail_actions.messages`, v25 `mail_done.messages`; `ensureQueueSchema` adds both when a build from between steps left them out.
