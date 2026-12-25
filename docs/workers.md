# Workers

A worker is another Mac that runs Claude for you, while you stay on your main Mac (the hub). You choose a worker per task in [Orca](https://github.com/stablyai/orca) under **Run on**, so the agent's CPU and memory come from that Mac. `ccm worker` sets a worker up from the hub with one command and keeps it in step.

> Workers must be the same kind of Mac as the hub (macOS on Apple silicon, or macOS on Intel). Linux workers are planned.

## Before you start (once per worker)

1. Use the **same user name** on the worker as on the hub (`whoami` on the hub). Paths then match on every machine.
2. In System Settings → General → Sharing, turn on **Remote Login**.
3. Install [Tailscale](https://tailscale.com/download/mac) (the Standalone build) on the hub and the worker, signed in to the same account.
4. On the worker, keep it awake and install Apple's command-line tools:
   ```sh
   sudo pmset -a sleep 0 disksleep 0 womp 1 autorestart 1
   xcode-select --install
   ```
5. On the hub, give the worker a short SSH name and copy your key to it:
   ```sh
   # ~/.ssh/config
   Host worker1
     HostName <tailscale name of the worker>
     User <your user name>
   ```
   ```sh
   ssh-copy-id worker1
   ssh worker1 'echo ok'     # must print ok without a password
   ```
6. In Orca, add the worker under Settings → SSH.

## Set up a worker

```sh
ccm worker add worker1 --accounts inbox2,inbox3
```

Run it in a terminal; the account logins are interactive. Each step prints ✓ or ✗, and running the command again is safe.

1. **check worker:** SSH works, the OS and architecture match the hub, and git is present.
2. **Claude Code:** installed with the official installer if missing.
3. **install ccm:** this `ccm` and `ccm-shim` are copied to `~/.local/share/ccm`, then `ccm install` runs.
4. **shell setup:** a marked block (`# >>> ccm >>>`) goes into the worker's `~/.zshenv` (PATH for SSH commands) and `~/.zshrc` (`ccm shell-init zsh --worker`). The worker block also defines a `claude` function, so in Orca panes `claude` always goes through ccm. ccm asks first unless you pass `--yes`.
5. **push shared setup:** `CLAUDE.md`, rules, skills, plugins, scripts, agents, commands, hooks, output styles and keybindings are copied (changes only, nothing deleted). `settings.json` is merged: your settings win, the worker's own hooks (Orca's) are kept, and the status line points at the worker's ccm. The hub's MCP servers go to `~/.claude-accounts/mcp-hub.json`, so the worker's `~/.claude.json` is never written. Auto-pick is turned on (`defaultAccount: best`), and the hub's auto-switch setting and resume prompt are copied, so a worker session that hits its limit resumes on another worker account.
6. **git identity:** your git `user.name`, `user.email` and `url.*.insteadOf` rewrites are copied to the worker. Credential settings are never copied.
7. **GitHub CLI:** `gh` (the hub's version) is installed into `~/.local/bin` from GitHub's releases if the worker has none. No Homebrew or sudo is needed.
8. **log in accounts:** each account that is not logged in yet runs `ccm add` on the worker. Copy the link it prints into the browser profile signed in to that account, then paste the code back.
9. **GitHub login:** if `gh` on the worker is not signed in, `gh auth login --web` runs. Open the link it prints in any browser and enter the code. `gh auth setup-git` then lets git push and pull over HTTPS. Like the Claude logins, the token is never copied from the hub.
10. **doctor:** `ccm doctor --worker` runs on the worker. It skips main's login, which ccm never uses on a worker.

Never pushed: chat history (`projects`, `file-history`, `todos`, `plans`), logins (`.credentials.json`) and `~/.claude.json`. Logins are never copied between machines, because one machine's token refresh would log the other out. Each worker logs in once, per account.

Repositories are not copied. When you pick the worker under **Run on** in Orca, Orca offers to clone the project there. Work moves between machines through GitHub, so push from one Mac and pull on the other.

## Add another worker

Repeat the steps in **Before you start** on the new Mac with a new SSH name, then run `ccm worker add worker2 --accounts ...`. Give each worker different accounts for the most total room. One account can still be on several workers, since each one logs in separately.

Tailscale adds `-1` to a name that is already taken, so a second Mac called `mac-mini` shows as `mac-mini-1`. Use the name `tailscale status` prints as the `HostName`.

## Day to day

```sh
ccm worker status      # load, free memory, running Claude sessions, ccm version, logins
ccm worker sync --all  # after you change skills, plugins, settings or MCP servers on the hub
ccm worker list
```

On a worker, plain `claude` starts on the worker account with the most room, judged from cached usage, and with your hub's default Claude args (`ccm config show`). `worker add/sync` copies those args to the worker. If they include `--dangerously-skip-permissions`, every plain `claude` on the worker runs without permission prompts, including ones started by scripts. `ccm inbox2` or `ccm use inbox2` still picks an account explicitly.

## Shared usage

The hub and its workers share what they know about each account's usage, so all of them see the newest numbers and they do not all ask the usage API.

- **When:** while `ccm <name>`, the dashboard, or an auto-switched T3 or SDK session is open on the hub, the hub trades readings with every worker over SSH about once a minute, and within seconds of a limit hit on the hub. A limit hit on a worker reaches the other Macs within about a minute. `ccm status` and the status line on the hub also ask the workers before they fetch, and send them what they fetched.
- **Which accounts match:** accounts are matched by email. Names can differ between Macs, and `main` and a named account of the same login both get the reading. The same email in two organizations is kept apart, because each has its own quota.
- **What is sent:** usage percentages, reset times, the time of the reading or limit hit, the email and the account id. Tokens, account names, login state and error messages are not sent. An account that is logged out on a Mac stays logged out there.
- **When the hub is asleep** or none of these is open on it, each worker uses its last shared readings for a few more minutes and then fetches for itself, as it would without a hub.
- **Turning it on:** there is nothing to set up, but every worker needs a ccm with this feature. Run `ccm worker sync --all` after updating the hub. An older worker is left alone.
- **Problems:** `ccm worker status` says which worker usage could not be shared with, and why. A worker that cannot be reached is tried again after 2, 5, then every 10 minutes. Macs whose clocks differ by more than 30 seconds do not share: turn on "Set time and date automatically" on both.

## Notes

- **Logins on workers are files.** Over SSH the macOS Keychain is locked, so Claude Code keeps each login in that account's `.credentials.json` (mode 0600). ccm reads it there; it never writes it.
- **Chats stay on the worker** that ran them. They are shared between that worker's accounts, not with the hub.
- **MCP runtimes** (`npx`, `uvx`) are not installed for you. If your MCP servers need them, install them on the worker yourself, for example `brew install node uv`.
- **Logging in:** the login link should open in a browser signed in to that account. If the browser is signed in to another Claude account, use a private window, or the wrong account logs in.
- **Network:** a worker on 2.4 GHz Wi-Fi can be slow enough to make SSH lag. Use 5 GHz or Ethernet. `ccm worker status` shows whether each worker is reachable.
- **Auto-switch** is copied from the hub. A worker switches only between its own accounts. When all of them are limited, it waits for the soonest reset.
- **FileVault and reboots:** after a reboot, a worker with FileVault waits at the unlock screen, and SSH and Tailscale come back only after you unlock it.
