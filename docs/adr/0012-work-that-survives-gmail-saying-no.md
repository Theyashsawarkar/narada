# 12. Work that survives Gmail saying no: a fetch queue, a change queue, send retries

**Status:** Accepted, extends [ADR 3](0003-one-outbox-agents-ask.md)  
**Date:** 2026-12-03

## Context

In late November 2026 mail stopped arriving for over a week. Gmail answered part of each sync with "Quota exceeded … Units per minute per user", and the sync saved its place in Gmail's change feed (the history id) only when every changed thread had downloaded. One refusal threw the whole sync away, so each retry listed a longer week of changes and downloaded the same oldest threads first, and never reached new mail. narada paced itself at a fixed 40 quota units a second, but Google refused well below that, and retries weren't counted against the pace.

Mail changes (read, archive, star, labels, trash) were one Gmail call per thread, made once: a failure showed an error, the local copy kept the change, and Gmail never got it. Marking a few hundred threads read was a few hundred calls. Sends that failed for a passing reason (a timeout, Google's 5xx, no network) failed for good; and the HTTP layer retried a send on a 5xx by itself, which could send it twice when Google had sent it before failing.

## Decision

- **A sync never loses its work.** The threads Gmail's change feed names go into a per-account queue (`mail_pending`) and the history id moves on at once. A sync downloads from the queue, newest first, taking each thread off as it lands; when Google refuses, it stops starting new downloads and the rest wait for the next sync. A sync stops cleanly shortly before its time limit; older-mail backfill waits until the queue is empty.
- **Pacing adapts, for every narada at once.** Every attempt, a retry too, takes from the quota bucket. A rate limit halves the rate (down to 2 units a second, once per refusal, not once per call in flight) and rests Gmail calls for Google's minute, with no burst saved up over the rest; ten seconds without a rate limit earn 1 unit a second back, up to 40. The rest and the rate are kept in a small file per account, so the daemon, the screen, the command line and agents all hold back together. What you do goes first: catch-up downloads are background calls, which leave room in the pace and take nothing while one of your own calls (a change, a send) waits. A call's time limit starts once it has its turn. A call refused as too fast returns at once (its caller's queue tries again) instead of resting inside the call; a server hiccup is retried in the call twice, quickly, and only when the call is safe to repeat.
- **Mail changes go through a queue** (`mail_actions`). The local copy changes at once; the change is saved, then sent: label changes to three or more threads go as `messages.batchModify` calls (up to 500 message ids, 50 units, instead of 10 a thread), the rest one call a thread. A batch Gmail refuses as too big is halved and sent again; a batch refused for another reason goes one thread at a time, so one bad thread can't hold back the others; a thread refused for good is undone locally and kept as a failed change with Gmail's reason. Passing failures wait 15 s, 30 s, 1, 2, 5, 10 m, then every 30 m, for 12 tries in a row (progress starts the count over). A sync applies changes still in the queue over what Gmail sends, so the screen never flips back. `narada mail queue` shows, retries and cancels them. The caller gets "saved; it goes by itself", not an error.
- **Sends that fail for a passing reason go again**: back to `queued`, still ◷, at 30 s, 1, 2, 5, 10, 20, 30 m, then hourly, for 8 tries. A refusal (4xx) fails at once. Repeating is made safe: every mail carries narada's own Message-ID, and a retry first looks for it in Gmail (`rfc822msgid:`); a chat message carries a request id, which Chat answers with the message it already made. The HTTP layer no longer repeats non-idempotent calls on a 5xx. WhatsApp keeps its own delivery and is not retried this way.

## Consequences

- A week offline, or a stretch of rate limits, catches up by itself, newest mail first, at whatever pace Google allows.
- A change can show done on the screen before Gmail has it; the screen's top bar, `narada status` (`queued_threads`, `refused_changes`, `catching_up`) and `:queue` / `narada mail queue` say when something waits.
- A mail retried after a lost answer is sent twice only if Gmail replaced narada's Message-ID, which it doesn't for API sends.
- The local copy only moves forward: threads keep Gmail's version (history id), and an older download or change-feed record never overwrites a newer state (v21). Label-only records in the change feed are applied without downloading.
- Schema v18 adds `mail_pending`, `mail_actions` and `outbox.attempts`; older binaries ignore them (a change queued by a new binary waits for one).
