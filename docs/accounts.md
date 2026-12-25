# Accounts

How to add, log in, and remove Claude accounts. `main` is your existing `~/.claude` login; it is never moved or deleted.

## Add an account

```sh
ccm add work
```

multiclaude creates the account, links your shared setup, then **copies a login link to the clipboard**. It never opens your default browser, because that browser is usually signed in to a different Claude account. Paste the link into the browser profile or private window that is signed in to the right one, finish the login, and multiclaude checks the email matches.

Pick where the link goes with `--open` (remembered per account):

| Mode | What happens |
|---|---|
| `copy` (default) | Link copied to the clipboard and printed. No browser opens. |
| `incognito` | Opens in a new Google Chrome incognito window. |
| `chrome:<Profile>` | Opens in that Chrome profile, e.g. `--open chrome:"Profile 2"`. |

If Chrome cannot be opened, multiclaude falls back to `copy`. Only Claude links are ever copied or opened. Log in again any time with `ccm login <name>`, or every logged-out account with `ccm login --all`.

## Remove an account

```sh
ccm remove <name>            # unregister (files kept), asks [y/N]
ccm remove <name> --purge    # also delete its folder and Keychain login
ccm remove <name> --yes      # no confirmation prompt
```

On the hub, `ccm remove` also removes the account on every worker (`ccm worker list`) that has it, with the same `--purge` choice, and drops it from that worker's account list. A worker that cannot be reached keeps the account; the warning prints the command to run there.

`main` cannot be removed. T3 instances are not removed.

## Copied chats

Claude Code (2.1.345 and later) ties each chat to the account that started it. When a chat moves to another account (auto-switch, `ccm continue`, or resuming it yourself), Claude Code copies it into a new chat owned by that account and names the copy after its first prompt plus `(Branch)`. Without cleanup, the chat list fills with near-identical copies whose titles no longer say what the chat was about.

multiclaude cleans this up, so `/resume` shows each conversation once, under a name that says what it is about. It tidies the folder you launch in before and after every launch, and (with auto-switch on) while Claude runs, shortly after each account switch:

- **Old chat archived.** Once a copy holds everything you typed that opening the original would show, the original moves to `~/.claude-accounts/chat-archive/<folder>/`. Nothing is deleted. A prompt you took back (rewound and typed again) stays in the archived original only. If you kept typing in the original after the copy was made, both are real branches: both stay, and may have the same name.
- **Unused and empty chats archived.** That is a copy nobody wrote in when another chat holds its content, and a chat without a single message (only `/clear` or `/model`, or only a title) that has been closed for 10 minutes.
- **Name restored.** A chat titled `… (Branch)`, `Branched session …`, after a ccm resume prompt or just "continue" gets the name the conversation started with. If it never had one, it is named after its first real prompt, or else its folder and date. A name you set with `/rename` or `--name` is kept, and so is the chat's place in the list.
- **Open chats.** A chat open in a running Claude is never archived. A copy that is open is renamed only while its transcript has been still for 3 seconds; Claude picks the new name up during its next reply. An open chat Claude has not named yet is left alone.
- **Saved files stay.** The folder of tool output beside an archived chat is not moved, because the copies still refer to it.

Run `ccm chats --all --dry-run` to see what would change across every folder, `ccm chats --all` to apply it, and `ccm chats restore --all` to bring archived chats back. Workers tidy their own history the same way once `ccm worker sync` gives them this version.
