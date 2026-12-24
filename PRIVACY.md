# Privacy policy

*Last updated: 24 December 2026*

narada is a free, open-source mail and chat client that runs on your own
computer. It is made by Yash Sawarkar (theyashsawarkar@gmail.com). This page
says what narada does with your data, in particular the data it gets from
your Google account.

## The short version

- narada runs on your computer. **There is no narada server**: your mail,
  chats and sign-in never pass through anything run by the developer.
- narada talks only to Google (Gmail, Google Chat, People) and, if you link
  it, WhatsApp, directly from your computer.
- Nothing is sold, shared, used for advertising, or used to train AI models.
- No analytics, no tracking, no crash reports leave your computer.

## What narada reads from Google, and why

When you sign in, you allow narada to use these Google APIs on your behalf:

| Permission | What narada does with it |
|---|---|
| Gmail (`gmail.modify`) | Shows your mail, lets you search, read, write, reply, send, label, archive, trash and mark it read, the things you ask for in the app |
| Google Chat (work accounts only) | Shows your chats and spaces and sends the messages you write |
| Your basic profile and contacts (People API) | Shows names instead of bare addresses, and completes addresses you have written to before |

narada uses this data only to show it to you and to do what you ask in the
app. It does not read your data for any other purpose.

## Where your data is kept

- **A local copy** of your mail and chats is kept on your computer, in
  `~/.local/share/narada/`, so the app opens instantly and works offline.
  Only you (your computer user) can read it.
- **Your sign-in** (a Google refresh token) is kept in your system keyring,
  or, where there is none, in a file only your user can read.
- Nothing is copied anywhere else.

To delete everything: run `narada auth remove <account>` for each account
(this signs narada out), delete `~/.local/share/narada/`, and remove narada
from [your Google account's connected apps](https://myaccount.google.com/permissions).

## AI features

narada can ask an AI assistant to summarise mail or draft a reply. This only
happens **when you ask for it** (for example the "write with Claude" key), and
only the messages needed for that request are sent, from your computer, to
the AI program you configured (by default the Claude Code command-line tool
you installed and signed in to yourself; its own privacy policy applies). The
developer never receives this data. Data from Google is not used to develop,
improve or train any AI or machine-learning model.

## Sharing

narada does not sell, rent, transfer or share your data with anyone. The
only places your data goes are the ones you send it to: Google, when you send
mail or chat; WhatsApp, when you send a message; and the AI program, when you
ask it for help.

## Google API Services User Data Policy

narada's use and transfer of information received from Google APIs adheres
to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy),
including the Limited Use requirements.

## Children

narada is not meant for children under 13 and does not knowingly collect
data from them.

## Changes

Changes to this policy are published on this page and in the project's
history on [GitHub](https://github.com/Theyashsawarkar/narada).

## Contact

Questions or requests: theyashsawarkar@gmail.com, or
[open an issue](https://github.com/Theyashsawarkar/narada/issues).
