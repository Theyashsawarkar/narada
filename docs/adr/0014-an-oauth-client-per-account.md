# 14. An OAuth client per account, and accounts added from the screen

**Status:** Accepted  
**Date:** 2026-12-24

## Context

narada had one OAuth client (`client.json`) for every account. A client whose consent screen is **Internal** (the easy choice for a Workspace account: no Google review) refuses everyone outside its organisation, so a personal Gmail got `Error 403: org_internal`. Making that client External doesn't help a personal setup either: a Cloud project owned by a personal Google account can build Google Chat apps "for personal use" only, so Chat for a Workspace account needs a project inside that Workspace, while mail for a personal Gmail wants a project the person owns.

Adding an account also meant leaving the screen for `narada auth add`, and so did signing in again after Google signed narada out.

## Decision

- An account may have its own client: `~/.config/narada/client-<account>.json` (`narada auth setup <file> --account NAME`, or `c` in the sign-in opened from the screen). Signing in and every later token refresh use `Paths.AccountClientFile(account)`, which falls back to the shared `client.json`. A refresh token belongs to the client it was issued to, so an account keeps the client it signed in with.
- The screen opens the same sign-in as first-run setup (`Space g A`, `:signin [account]`) over itself; `Esc` goes back, and after the first sync the screen shows the new account. A signed-out account signs in again the same way.

## Consequences

- Work (mail + Chat) on the organisation's project and personal Gmail on a personal, published External project live side by side, switched with `Space g a`.
- Replacing `client.json` still signs out every account that uses it; installing a client for one account touches no other.
- A personal project's consent screen needs a privacy policy to be published (PRIVACY.md, TERMS.md, served as privacy.html and terms.html); without publishing, Google expires its sign-ins after 7 days.
