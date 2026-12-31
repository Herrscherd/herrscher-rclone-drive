# herrscher-rclone-drive

**The drive connector of herrscher, on rclone.** It gives the `drive` family of
herrscher its kinds (Google Drive, Dropbox, OneDrive, Proton Drive, S3 and
Cloudflare R2) and its operations, and owns everything rclone needs to reach
them. herrscher does the rest: the verbs, the self tools, the access of each
agent, the approval of each write, the journal, the quotas and the local files.

Category: connector. Port: `connector.Connector`. Family: `drive`.

## Install

Install [rclone](https://rclone.org) once (`sudo pacman -S rclone`,
`brew install rclone`, or the script of rclone.org). Nothing else: herrscher
compiles the plugin in.

`HERRSCHER_RCLONE` names another command than `rclone`, split on spaces.
`herrscher health` shows the rclone version on its `drives` line.

## Kinds

| Kind | Sign in | Settings |
|---|---|---|
| `gdrive` | browser, through rclone; a session may ask for one | `--peer-folder`, optional, see [Peers](#peers) |
| `dropbox` | browser, through rclone; a session may ask for one | `--peer-folder`, optional, see [Peers](#peers) |
| `onedrive` | browser, through rclone; a session may ask for one | `--peer-folder`, optional, see [Peers](#peers) |
| `proton` | username, password and two factor code, once | `--username`, the password and the code typed or read from `--secret-env` and `--code-env`, never stored by herrscher; `--peer-folder`, optional, see [Peers](#peers) |
| `s3` | access key | `--access-key`, `--region`, `--endpoint`, `--provider` (AWS by default), the secret typed or read from `--secret-env`; `--peer-folder`, optional, see [Peers](#peers) |
| `r2` | access key | `--account`, `--access-key`, the secret typed or read from `--secret-env`; `--peer-folder`, optional, see [Peers](#peers) |

## Operations

| Operation | Effect | Parameters |
|---|---|---|
| `drive ls <drive> [path]` | read | one level of a folder, 1000 entries at most |
| `drive read <drive> <path> [--to file]` | read | the file, streamed, 64 MiB at most |
| `drive write <drive> <path> --from file` | write | sends a file, 64 MiB at most |

## Peers

A drive can offer one folder to the peers of herrscher, named by `--peer-folder`
(for example `Herrscher/Deposits`). The folder is a relative path inside the
drive: no leading slash, no `..`, no `.`, no empty segment, no backslash. A drive
without a peer folder offers nothing, and every peer deposit into it is refused.
A wrong peer folder is refused each time a peer asks for the drive; `ls`, `read`
and `write` do not look at it.

A peer deposit writes one new file into a folder of the offered folder:

- the folder must already exist; the plugin never creates it;
- a file of the same name already there is never overwritten;
- the content is read whole, 64 MiB at most, and checked against the size the
  peer announced before anything is sent;
- a deposit never removes a file, its own included;
- the reference returned is the path relative to the offered folder;
- a failure before rclone starts the upload is reported as not sent; a failure
  after it started is reported as outcome unknown, and the plugin never retries it;
- deposits into one drive are serialised by `deposit-<drive>.lock` in the drive
  directory. The lock does not cover another tool: a file it writes under the
  same name between the check and the upload is not protected;
- on Google Drive the plugin passes `RCLONE_DRIVE_SKIP_SHORTCUTS=true`, so
  shortcuts are skipped and a deposit cannot follow one out of the offered folder.
  A shortcut with the name of the deposited file is not seen either: it stays as it
  is, next to the new file of the same name.

## Sharing

A Google Drive can share one file of its offered folder with named addresses,
read only. The share goes through the `driveapi` sharing interface; the other
kinds do not offer that interface, so a peer knows it before it deposits a file.

- The file is named by its path relative to the offered folder. A folder, a file
  without a Drive id, or a path outside the offered folder is refused, and nothing
  is sent.
- Google Drive accepts two entries with the same name in one folder. Before any
  write, every level of the path, from the root of the remote down to the file, is
  listed: the offered folder, each folder below it, and the file itself. If another
  entry at one of those levels has the same name, or a level is too long to list in
  full (more than 1000 entries), the share and the unshare are refused and nothing
  is sent.
- The link given back is the web link Drive gives the file. It must be `https` on
  `google.com`; any other link is refused before a grant is written.
- Each address gets a `reader` permission for a user, with
  `sendNotificationEmail=false`: Google sends no notification mail. The plugin
  sends no mail either.
- An address that already has access is left alone and is not counted as granted.
  Addresses are compared without case, and a repeated address is granted once.
- The access token is read from `rclone config dump`, under the shared lock, and
  sent only to `https://www.googleapis.com`. Redirects are not followed, so the
  token never goes to another host. A rejected token asks the operator to sign in
  to the drive again, unless the outcome of a write is already unknown: that
  outcome keeps its own message.
- A grant the drive refuses with HTTP 400 stops the share and names the address and
  the HTTP code. A grant refused with HTTP 403 stops it too: the message names the
  address and the code, and says the account may lack the right to share the file,
  because a domain policy or the account's rights can refuse as well. The grants
  made before it are returned with the error.
- When a grant gets no answer, or a 5xx, the plugin reads the file's permissions
  again: an address there counts as granted; an address not there is reported as
  not granted; if that reading fails too, the outcome is reported as unknown. A
  failed grant is never retried.
- The `config dump` output is read up to 1 MiB. A longer one is refused as a whole,
  never parsed cut short.
- Unsharing takes back the direct reader permission of each address. A reader
  access held by hand on the same address is taken back too. Inherited access is
  left alone. A removal answered with HTTP 404 means the access is already gone:
  it is not a failure, and the address is not listed as still shared. A removal
  that fails does not stop the others, and the error names the addresses still
  shared.
- When `Unshare` fails before it reads the access (a duplicate name, a file not
  found, a missing token, a failed `config dump`), nothing is removed, and the error
  names every address asked for, with the cause kept.
- The messages the operator reads (refusals, missing link, duplicate name, no
  answer, too many permissions, configuration too large) come from the French and
  English catalogue. The causes kept under them stay the Google or rclone errors,
  for `errors.Is` and `errors.As`.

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
