# herrscher-rclone-drive

**The drive connector of herrscher, on rclone.** It gives the `drive` family of
herrscher its kinds (Google Drive, Dropbox, OneDrive, Proton Drive, S3 and
Cloudflare R2) and its operations, and owns everything rclone needs to reach
them. herrscher does the rest: the verbs, the self tools, the access of each
agent, the approval of each write, the journal, the quotas and the local files.

Category: connector. Port: `contracts.Connector`. Family: `drive`.

## Install

Install [rclone](https://rclone.org) once (`sudo pacman -S rclone`,
`brew install rclone`, or the script of rclone.org). Nothing else: herrscher
compiles the plugin in.

`HERRSCHER_RCLONE` names another command than `rclone`, split on spaces.
`herrscher health` shows the rclone version on its `drives` line.

## Kinds

| Kind | Sign in | Settings |
|---|---|---|
| `gdrive` | browser, through rclone; a session may ask for one | none |
| `dropbox` | browser, through rclone; a session may ask for one | none |
| `onedrive` | browser, through rclone; a session may ask for one | none |
| `proton` | username, password and two factor code, once | `--username`, the password and the code typed or read from `--secret-env` and `--code-env`, never stored by herrscher |
| `s3` | access key | `--access-key`, `--region`, `--endpoint`, `--provider` (AWS by default), the secret typed or read from `--secret-env` |
| `r2` | access key | `--account`, `--access-key`, the secret typed or read from `--secret-env` |

## Operations

| Operation | Effect | Parameters |
|---|---|---|
| `drive ls <drive> [path]` | read | one level of a folder, 1000 entries at most |
| `drive read <drive> <path> [--to file]` | read | the file, streamed, 64 MiB at most |
| `drive write <drive> <path> --from file` | write | sends a file, 64 MiB at most |

## Desktop interface

The desktop app adds a Drive entry to its rail. Its Drives view (Lecteurs in French) lists the connected drives and the files at the root of each one. The list of drives is read again every 60 seconds, and the files of each drive every 300 seconds, so a change made outside the app shows up without reopening the view. The declaration is the `ui/` folder, `ui/ui.json` and its icons, embedded in the plugin and checked by the tests.

## What it keeps

The plugin keeps its rclone configuration in the directory herrscher gives the
family, `drives/rclone.conf` beside herrscher's `state.json`, readable by the
operator alone. It never touches `~/.config/rclone`: every rclone it starts gets
`--config` on that file and an environment with every `RCLONE_` variable
removed.

- The OAuth tokens and the Proton sessions live in `rclone.conf`, written by
  rclone alone and refreshed by rclone.
- Every rclone run that may refresh a token holds a shared lock,
  `rclone.conf.lock`; a sign in or a removal holds it alone, and closes a gate,
  `rclone.conf.gate`, that every new run passes first, so steady reads cannot
  starve it.
- An S3 or R2 drive never enters `rclone.conf`: its settings stay with the
  drive in herrscher's catalogue, its secret in herrscher's secrets store, and
  both reach rclone as `RCLONE_CONFIG_<NAME>_*` variables in the environment of
  each run, so it takes no lock.
- A browser sign in a session asked for runs `rclone authorize` in the daemon
  with no lock held, hands each link to herrscher, which posts it to the
  operator alone, then writes the remote with `rclone config create` and
  `rclone config update`, the token passed as `RCLONE_RESULT` in the
  environment of one run, never in argv.
- A Proton sign in hands the password to `rclone obscure -` on stdin, then
  passes it and the code as environment variables of one run alone.

## Development

`scripts/check.sh` runs the whole chain: tidy, golangci-lint, the comment
check, the tests with `-race`, the build and govulncheck. The tests that run a
fake rclone need a POSIX shell; the Windows job runs the others.
