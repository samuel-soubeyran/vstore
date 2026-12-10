# VStore
VStore is a file based, encrypted and versioned KV store.
The underlying storage is a git repository. The data is encrypted and decrypted from files.

## Usage
```
vstore (get|set|create|remove) <file path> [<json pointer>]
vstore (ls|info|reset)
```

```
echo 'john.doe@gmail.com' | pbcopy        # Windows: Set-Clipboard
vstore set credentials/gmail /login       # value from the clipboard
vstore set credentials/gmail /password -g # generated value
vstore set credentials/gmail /note -e     # typed value, multi-line allowed
vstore get credentials/gmail
> {"login":"john.doe@gmail.com","note":"...","password":"..."}
vstore get gmail /login                   # fuzzy path; value is also copied to the clipboard
> john.doe@gmail.com
vstore remove credentials/gmail
vstore reset
> Trying to delete: <user cache dir>/vstore
> Successfully deleted: <user cache dir>/vstore
```

## Details
On first use VStore asks for a master key and a remote repository. The master key encrypts
the data; changes are committed and pushed to the remote. The remote and master key are
stored in a settings file encrypted with the local password.

The local password comes from `VSTORE_PASSWORD`, or a prompt when it is unset. The prompt
keeps it out of shell history.

Paths are fuzzy-matched. For `get` and `remove`, a single match is used; several matches
show a picker. For `set`, any match shows a picker that also offers the typed path as a new
file.

Paths follow one rule on Windows, macOS and Linux, so a store checks out on all three:
- `/` separates folders; `\` is accepted and converted
- names match regardless of case; a new file reuses the spelling of existing folders
- rejected: `< > : " | ? *`, control characters, a leading space, a trailing dot or space,
  Windows reserved names (`con`, `nul`, `com1`, ... with or without extension), names
  starting with `.`
- accented names are stored in Unicode NFC
- `.DS_Store`, `desktop.ini` and `Thumbs.db` are ignored

The JSON pointer's leading slash is optional: `login` means `/login`.

Every write pulls first and stops if the pull fails. If a push fails after a commit, the
change stays local and is pushed on the next run.

## Environment
| Variable | Use |
|---|---|
| `VSTORE_PASSWORD` | local password |
| `VSTORE_GIT_TOKEN`, `VSTORE_GIT_USER` | HTTPS remote credentials |
| `VSTORE_SSH_KEY`, `VSTORE_SSH_KEY_PASSPHRASE` | SSH key file; without it the SSH agent is used |
| `VSTORE_HOME` | store location, default `<user cache dir>/vstore` |
| `VSTORE_DEBUG` | print stack traces on errors |

On Windows the SSH agent may not be found (go-git v4 targets Pageant); set `VSTORE_SSH_KEY` if pushes fail.
In Git Bash, `/login` is rewritten to a Windows path; write `login` or set `MSYS_NO_PATHCONV=1`.

## File format
`VST2 | salt(32) | nonce | ciphertext | tag`, AES-256-GCM, key from PBKDF2-SHA512 with
210,000 iterations. Files from older versions (no `VST2` prefix, 4,096 iterations) are still
read. The settings file is upgraded on first read; content files on their next `set`.

## Disclaimer
I'm not a security expert. Use at your own risk.
