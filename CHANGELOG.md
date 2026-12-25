# Changelog

Notable changes to multiclaude. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- The hub and its workers share usage: a reading or limit hit on one Mac is used on all of them, matched by email, so the other Macs do not fetch it again. Run `ccm worker sync --all` to turn it on for existing workers. `ccm worker status` shows problems.
- Dashboard: `i` shows everything about the selected account, including the percentage left in each window.

### Changed

- The message sent when a chat continues after a limit is now "Continue where you left off." instead of a paragraph. `auto-switch-prompt` still replaces it.
- A chat keeps one name when it moves between accounts: in `/resume`, the window title and the prompt box. Claude Code's "(Branch N)" copies get the original name back, the replaced originals and chats without a message leave the list (archived, `ccm chats restore` brings them back), and a chat without a name is named after its first real prompt.
- Fewer usage API requests: accounts whose numbers do not change are fetched every 6, then 10 minutes instead of every 3, and an expired login (HTTP 401) is retried after 5, then 10 minutes instead of 2.

### Fixed

- A chat that moved to an account that had never opened its folder stopped at "Trust this folder?". Auto-switch now carries trust in that folder over from the account it leaves.
- Text in a chat that looks like Claude Code's account dialog can no longer make auto-switch type keys.
- Auto-switch got stuck on Claude Code's "This session belongs to another account" dialog when claude was slow to redraw: it pressed keys too early and chose Exit or Go Back. It now waits for each key to show on screen.
- Auto-switch skipped accounts that had reset, took the first account after a wait instead of the best one, trusted old usage numbers, and gave up on an expired login. It now checks its choice and moves on to the next account.
- An account whose payment is past due is skipped for 6 hours and shown as `payment due`, instead of ending the chat.
- Tidying chats (`ccm chats`) no longer moves the folder of saved tool output that copies still refer to.
- Two accounts of one login could show different usage when only one of them could fetch it. Both now use the newest reading.
- Small terminals hid data. The dashboard dropped the state and reset columns and cut long lines; it now shows each account as a short block when the table does not fit, wraps the rest and scrolls. `ccm status` wrapped into a mess; it now prints a block per account on narrow terminals (piped output is unchanged). The status line segment moves to its own line when Claude Code would cut it.

## v0.2.0 - 2026-11-24

### Added

- `ccm worker add|sync|status|list`: set up other Macs as workers over SSH and keep them in step (for Orca SSH hosts).
- `ccm config set default-account best`: plain `claude` starts on the account with the most headroom.
- `ccm list --json` and `ccm shell-init zsh --worker`.
- `ccm worker add` copies your git identity, installs `gh` and signs it in to GitHub on the worker.
- `ccm worker add|sync` copy the hub's auto-switch setting and resume prompt to the worker.
- `ccm doctor --worker` skips main's login check. Worker setup uses it, since ccm never logs main in on a worker.

### Changed

- The best account (`ccm best`, `continue`, dashboard ★, auto-switch) now uses up weekly quota that expires soonest first, instead of picking the most headroom. Accounts with under 10% left in either window are used only when nothing else is free.
- Dashboard: new 7D RESET column (gold when quota is left and it resets within 24h), and the Details panel says why ★ picked its account.
- A Max account with no 5h window shows `no limit` instead of `idle`.
- Logins are also read from an account's `.credentials.json` when the Keychain has none (SSH sessions).

### Fixed

- `ccm best`, `continue` and the dashboard counted a window as used even after its reset time passed (auto-switch already did not).
- Chat history (`projects`, `file-history`, `todos`, `plans`) is shared even when `~/.claude` has none yet, as on a fresh worker. Before, each account kept its own chats there, so an auto-switch resume on another account failed with "No conversation found". `ccm sync` merges chats that were already split.

## v0.1.0 - 2026-11-23

First public release.

### Added

- Per-account Claude Code logins with a shared setup, shared MCP servers and shared chat history.
- Terminal dashboard (`ccm`, `ccm dash`) with 5-hour and 7-day usage per account.
- `ccm status`, `ccm best` and `ccm continue`.
- Claude status line segment (`ccm statusline install`).
- Default and per-account Claude arguments (`ccm config`).
- Auto-switch to another account when a usage limit is hit, for terminal and T3 Code / SDK sessions.
- T3 Code integration (`ccm t3-sync`).
- `ccm doctor` to check and repair the setup.
- `ccm version`.
- Release archives for Apple silicon and Intel Macs, with an install script.
