# aws-tui

Guide for anyone working on this repository, people and coding agents alike.
This file is the single source of truth: tool-specific files (`CLAUDE.md`,
etc.) only point here, so put project knowledge in this file.

Fork of [bporter816/aws-tui](https://github.com/bporter816/aws-tui): a k9s-style
terminal UI for AWS, written in Go with tview/tcell and AWS SDK v2.

Remotes: `origin` = the fork (git@github.com:sergiustheblack/aws-tui.git, work
goes to `main`), `upstream` = the original repo (pull updates with
`git fetch upstream && git merge upstream/main`).

## Build & test

A local Go toolchain (see `go.mod` for the version) works as usual
(`go vet ./... && go test ./...`). Without one, use Docker:

```sh
# tests + vet
docker run --rm -v "$PWD":/src -w /src -e GOFLAGS=-buildvcs=false golang:latest \
  sh -c 'go vet ./... && go test ./...'

# binary for your machine (set GOOS/GOARCH, e.g. darwin/arm64, linux/amd64);
# ./aws-tui is gitignored
docker run --rm -v "$PWD":/app -w /app -e GOOS=darwin -e GOARCH=arm64 golang:latest go build -o aws-tui .
```

## Workflow

- After a change: run vet + tests, then rebuild `./aws-tui` so the maintainer
  can try it right away.
- Add tests next to the code (`*_test.go`); for UI behavior see below.
- Run `gofmt` only on files you touch — some upstream files are not
  gofmt-clean, and reformatting them makes merging `upstream` harder.
- Never use real AWS credentials or accounts for testing; use the fake
  endpoint below.
- Keep this file current when you add features, conventions or gotchas.

### Driving the real app

`hack/tui.sh` (needs tmux and python3) runs `./aws-tui` in a detached tmux
session against `hack/fake_aws.py` (a local endpoint: Route 53 has zone
`example.com` with records kept in memory, so edits can be tried; EC2 has two
instances, two volumes and key pair `deploy`, also in memory, whose state
changes at once; IAM
has users `alice`, with console access, keys, MFA, policies and a group, and
`bob`, with nothing) with fake credentials, so no real AWS account is touched:

```sh
hack/tui.sh start                 # extra env can follow, e.g. AWS_PROFILE=p1
hack/tui.sh start -- --allow-write   # app flags go after --
hack/tui.sh keys Down Down Down Down Down Down Down Enter Down Down Enter  # EC2 > Instances
hack/tui.sh keys / d b            # prints the screen after the keys
hack/tui.sh start -- --allow-write iam users   # open a view directly
hack/tui.sh stop
```

Unit tests can't catch focus/key routing bugs reliably; check those here.
Send `Escape` in its own `keys` call: followed at once by an arrow key, tcell
reads the pair as Alt+arrow.
`internal/app_test.go` also runs the app on a `tcell.SimulationScreen`.

## Layout

- `internal/app.go` — `Application`: layout (header / pages / footer), global
  key handling (`handleKey`), navigation stack, profile/region switching
  (`rebuild`), AWS config loading (`loadConfig`).
- `internal/table_view.go` — generic `TableView[T]` that almost every list
  view (~90, e.g. `ec2_instances.go`) is built on. Implements sorting
  (`Sortable`) and filtering (`Filterable`), see `internal/types.go`.
- `internal/ui/` — thin wrappers over tview widgets (`Table`, `Tree`, `Text`).
- `internal/registry.go` — `"Service.View"` → constructor, used by `rebuild`
  to reopen the current list view after switching profile/region.
- `internal/repo/` — AWS API calls; `internal/model/` — model types.
- `internal/config_picker.go` — popup list picker (region, profile, sort column).
- `internal/action_menu.go` — `showMenu`, a popup of actions with shortcut
  keys for views with more actions than fit in the header; `showMessage`.

Views not built on `TableView` (Tags, S3 objects, detail/policy pages) don't
get sort/filter.

## Features added in this fork

- `S` — sort by a column (picker). Same column again reverses; `(default
  order)` resets. Arrow in the header. Numeric / natural / case-insensitive
  compare, empty values always last (`utils.CompareValues`). Selection stays
  on the same item; sort survives refresh.
- `/` — filter rows (case-insensitive substring in any column) as you type,
  shown in the footer. Enter keeps it, Esc clears it; Esc in the table clears
  an active filter before going back.
- Pickers (`Ctrl+G` region, `Ctrl+P` profile, `S`) narrow the list as you type
  (prefix matches first), Backspace edits.
- Region defaults to `us-east-1`. Profile/region resolution follows the AWS
  CLI: picker choice > `AWS_REGION`/`AWS_DEFAULT_REGION` > profile region >
  `us-east-1`; `AWS_PROFILE`/`AWS_DEFAULT_PROFILE`, `AWS_CONFIG_FILE`,
  `AWS_SHARED_CREDENTIALS_FILE` are honored (the SDK does most of it;
  `readAWSProfiles` and `envProfile` cover the rest).
- `ui.Table.SetData` drops stale rows when the data shrinks.
- `--allow-write` flag (default off): without it the app never changes AWS
  resources. Header shows `WRITE ENABLED` when on. Write calls live in the
  repo and must check the flag themselves (`repo.ErrReadOnly`), and views add
  their edit key actions only when it is set.
- Route 53 records (`--allow-write` only): `n` new, `e` edit, `D` delete, via a
  form (`route53_record_edit.go`) and a confirmation listing the change batch.
  An edit is sent as DELETE old + CREATE new in one batch, so it fails rather
  than overwrite a record changed in the meantime; routing policy fields are
  kept. Relative names get the zone appended (`@` = apex). Alias records can
  be deleted but not edited.
- EC2 instances (`--allow-write` only): `s` start, `x` stop (or force stop,
  or hibernate if the instance is configured for it), `R` reboot, `D`
  terminate. EBS volumes: `a` attach (form lists instances in the volume's
  AZ), `d` detach (or force detach; a Multi-Attach volume asks which
  instance), `D` delete; the list has a STATE column. Every action goes
  through `Application.confirm` (`confirm.go`), whose default button is
  Cancel; the terminate dialog lists which EBS volumes get deleted with the
  instance. AWS does the state checks (e.g. termination protection), errors
  are shown as is. Views don't poll: Ctrl+R shows transitional states moving.
- EC2 key pairs (`--allow-write` only): `n` create (name, RSA/ED25519,
  .pem/.ppk; `ec2_key_pair_actions.go`). AWS returns the private key only
  once, so it is saved to a file (default `~/.ssh/<name>.<format>`, follows
  the name until edited) that is created with mode 0600 *before* the API call
  and never overwritten; it is removed if the call fails. If writing still
  fails, the key is shown in a dialog. `i` import takes a public key or a path
  to one; `D` deletes.
- IAM users (`--allow-write` only): `m` opens an action menu for the selected
  user (`iam_user_actions.go`), built after `GetLoginProfile` so it offers
  only what applies: enable console access / change password (form with
  Generate, which shows the random password and shows it once more after
  saving; "require reset at next sign-in" is on by default), require / stop
  requiring a password reset, disable console access (deletes the login
  profile; access keys keep working), delete. `D` deletes directly. Delete
  works like the console: it lists the password, access keys, signing certs,
  SSH keys, service-specific credentials, MFA devices (virtual ones are
  deleted, others only deactivated), inline/attached policies and groups in
  the confirmation and removes exactly those before `DeleteUser`, so
  anything added in the meantime makes IAM refuse. Steps already done are not
  undone if a later one fails.
- EBS volumes live under EC2 (`EC2.Volumes`, `aws-tui ec2 volumes`; the view
  is still `ebs_volumes.go` to ease upstream merges), as in the AWS console.
- S3 buckets in a region other than the selected one work: `repo.S3` caches
  each bucket's region (from `ListBuckets`' `BucketRegion`, else the
  `x-amz-bucket-region` header of `HeadBucket`) and sends that bucket's calls
  there (`inRegion`). Bucket list shows a REGION column.
- `aws-tui <service> [view]` (e.g. `s3`, `route53`, `ec2 security groups`)
  opens that view on top of the services tree (`internal/start.go`). Names
  match case-insensitively ignoring spaces/punctuation; a unique prefix or
  substring is enough, `serviceAliases` adds extra names (`ssm`). A service
  with one view opens it; one with several opens `defaultViews[service]` if
  set, else the tree with that service expanded. Bad names exit with an error
  before the UI starts.

## Decisions & gotchas

- Never write to `~/.aws/*` — those belong to the AWS CLI. The app has no
  config file of its own, so the last used region is not persisted. If that
  is wanted, add an app-owned file (e.g. `~/.config/aws-tui/`), keyed by
  account ID.
- tview `Pages`: once all pages are removed it focuses its own box behind the
  application's back and never blurs it; the root `Flex` then routes all keys
  to it (the filter input looked "hung" after a region switch). `clearPages`
  calls `app.SetFocus(pages)` to fix that — keep it when touching `rebuild`.
- The global key handler matches `KeyAction`s by `event.Name()`; while the
  filter input is open it passes every key through to it. Overlay pages
  (`overlayPages` in `app.go`: picker, error, form, confirm, menu, message)
  get all keys and close on Escape; add new overlays there.
- Tests must never reach AWS: point SDK clients at an `httptest` server
  (see `newFakeRoute53Repo`) and never call `loadConfig`/`NewApplication`
  with the real environment.
- In app tests use `typeKeys`, which waits for each key to be handled: tview
  reads key events and `QueueUpdate`s from different channels, so `sync`
  alone can run before the key is handled.
