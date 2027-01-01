---
title: Odin architecture
status: draft
date: 2026-10-12
related: [https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-10-11-yggdrasil-v0-spec.md]
style: reference
---

# Odin architecture

The orchestrator: the graph engine and the `ygg` CLI, with routing and the ledger as packages.

## Responsibilities

- Loads the graph pack and `factory.yaml`.
- Finds the project and the config of a new run (`internal/project`, `internal/cli/run_config.go`). `project.Find` is the
  nearest folder at or above the current one that holds `umbrella.yaml`; `ygg doctor`, `ygg project sync` and
  `ygg project guardrails` use it too. `project.At` takes the folder that `--project` names as it is, and refuses one
  with no `umbrella.yaml`. A project file that is there and cannot be read, a link to nothing too, stops the search, so
  a run never starts in the company in place of its product. With no `--config`, `ygg run` reads `factory.yaml` in the current folder, else the one in the
  work folder, and prints `project: <path>` and `config: <path>` once it has loaded. Only a file that is not there is passed over, so a
  broken one in the current folder is refused and never hidden by the other.
  `run.CommittedConfig`, which `ygg run clean --workspace` uses too, refuses one that was found so inside a project, the run's or another, unless its bytes are the blob at `HEAD` of the
  repository that holds it and `HEAD` is on no branch `ygg/<run-id>`: a run works in the project, so another may be a
  session's. The repository comes from the tree, never from a leaf's `.git` file, and `credentials.Expect` holds every
  part of the command to the bytes that were checked. The check rests on the sandbox, which mounts a leaf's git folder read-only: a run with no
  `sandbox` section has no such protection. A `HEAD` that a person detached at a commit of a run is on no branch, so the check does not see
  whose commit it is. The bytes are compared as they are: a file that `core.autocrlf` rewrote at the checkout is refused, and
  `--config` names it. A file below `.factory/` of a project is refused before git is asked. The check starts no program but git and
  fetches nothing: it checks no leaf out, and `GIT_NO_LAZY_FETCH` keeps a partial clone from a fetch (git 2.45, and 2.39.4 and 2.44.1 of
  the older lines; an older git ignores it). At the start of a run this lasts until no run can work in place; for the commands below that ask a run's engine, and for `ygg run clean --workspace`, it stays.
- Holds a run to its config (`continued`, `run.KeptConfig`): a command that goes on with a run, and one that starts the run's
  tracker adapter, refuses the recorded file when it lies inside a project and its bytes are not those of the run's
  `config_sha256`. `--config` on the command names the file to go on with; the run records it, with `config_changed`,
  in place of its own, and a run that is done beside its own.
  A config outside every project may change between commands, and is logged. What asks only the engine that the config
  names (`run rm --config`, `run clean`, `view status`) also takes a changed file that is committed (`run.EngineConfig`), and `run rm`
  a `--config` file with the recorded bytes. With no `--config`, `run rm` asks the engine of the first config that the runs recorded and that can be used, then of `factory.yaml` in the current folder; inside a project either counts only with the bytes that a run recorded (`run.KeptConfig`). `run.json` keeps each other config that the run used, and each that a grade read after its end (`earlier_configs`: path and hash),
  and `run report --redact` hides the values of all of them: it is refused when the current one lies inside a project and changed or is
  gone, unless `--config` names a copy of it, and it warns when any other changed or is gone, or when the run recorded none.
- Guards every file named `factory.yaml` in each repository of a run (`internal/guardrail`), with no list to name it:
  that file sets the roles, the caps and the sandbox of the runs started beside it. A land, a pointer move, a
  publication or a change of init that touches one stops at `guardrail-change`, for a person to approve that change alone: the
  stop shows it and the approval is tied to it as at a land (`guard_shown`). What a publication or init is about to write
  to the project is judged and shown as the tree it would make, built in an index of its own, before anything is written.
- Guards in the same way, in each repository of a run and with no list to name them, any path at or below `.ygg/guardrails`, and a path `.ygg`
  that is no folder: they say where the repository sits in the layers, and what guards it. In a repository that holds
  `.ygg/guardrails/hierarchy.yaml` before the change, `.pre-commit-config.yaml` at its top is guarded too, because its hook checks the layers. When git cannot
  say whether that file is there, the change does not pass. Upper and lower case do not count in these names. No entry of a
  `guardrails.yaml` takes one of them off; an entry that names the path adds its own reason. A repository that has none of these files is guarded as before.
  An approval to take the hierarchy file away releases the lint config too, for each change after that one.
  A repository that a run creates stops too when its first commit or the rest of its template holds such a path.
- Creates a repository in a run only at an `init` node with `creates: true`, which a graph that builds new software
  has, and there only the leaves that the spec names: a new leaf of the leaves file that the run's spec does not name
  is refused; only its path is compared. A graph that has such a node and no spec stage before it is refused at the
  start. An `init` node without the key creates none. In a project with no repository its run does not start. When no
  `init` node of the graph has the key, a spec that names a repository that the project lacks goes back to its node
  once, with the reason; the next time the run fails there, before a gate or a plan. So a spec goes back twice at
  most: once for an owner decision, once for a repository. `init` refuses such a leaves file too, before it creates
  more. That message names the graph and, for a library graph with a pin, the command that moves it. A run that an
  older `ygg` started, whose graph has no such key, does not go on without it: in a project with no repository it is
  not opened, except to export it. When its spec names a new repository, the run fails before the plan, and nothing is
  sent back, so the older program goes on as if it had not stopped; after that `init` refuses it. The message says to
  finish it with the program from before the last build or to start a new run. One is also created for a node of a
  graph whose own `pack.yaml` holds a recipe for it. It is made on this machine, inside the project, with no remote:
  Odin creates none on GitHub or any other host. A graph with no `init` node and no such recipe creates none.
- Judges where a run may start, and makes the run's own copy of the project (`internal/runcopy`; `ygg run` calls it through `command.beginCopy` before `run.Start`). `Spec.Begin` is told the branch, the start
  commit and the project file before a folder is made: `ygg run` prints them there, and refuses a graph that is not there and a step with no agent and model (`run.CheckGraph`).
  With `--disposable-clone`, and for `ygg bridge`, which makes a project of its own, the run works in place. `runcopy.Start`
  is the head of the default branch, the one that `refs/remotes/origin/HEAD` names: the local branch, else the
  remote-tracking one, and `main` in a project with no remote. A commit that is named, by id, branch or tag, counts
  before that. The commit must hold `umbrella.yaml`. `runcopy.Notes` gives a line for uncommitted files, commits of what is checked out that the start or the pin lacks, commits that
  `origin` lacks, a branch behind `origin`, a pin behind the leaf's default branch, and files in Git LFS. Both only read, and fetch
  nothing. A name or path from a repository is joined to a folder only when it is plain (`runcopy.GitDirOf`), and no
  part of the way is a symbolic link. A status names the git folder that Odin chose, takes no lock, leaves submodules
  out and turns the filter programs of the repository's config off, since a session can write a leaf's `.gitattributes`.
  In a repository with `core.splitIndex` git still gives the shared index file a new time; its bytes stay.
  Of the operator's git settings only their ignore file counts.
  `runcopy.Make` copies the project and each child that it lists into `<work>/runs/<run-id>/`. The project's copy has the name
  of its repository, with `_` for each `%`, `$` and `:`, which Docker Compose does not take for a part of a path, and a work folder with one in its path is refused; `copy.json` stands beside it, is
  written last, and holds what no sandbox may see: the operator's paths and git folders, the start commits, and the
  commits that the refs of the copy named. Each repository is cloned through git's transport, so it shares no file and
  borrows no object, and a commit that no branch holds is fetched by its id. A leaf comes from the git folder that the
  project's git folder holds (`modules/<name>`), also when its working folder is gone, or from the address in
  `.gitmodules` when it is not checked out. Such an address, or the `origin` that it is relative to, may hold no
  password, and a user part only over ssh: it would stand on a command line and in the copy. The leaf is then refused,
  with the command that checks it out. Each is on `main` at its start commit. A clone runs in a session of its own
  (`git.RunAlone`), so what git started ends with it when the run is interrupted, and no ssh asks in the terminal. The git folders of a
  copy name no folder of the operator, in their config, logs or `FETCH_HEAD`, unless the address of an `origin` is such a
  folder. `runcopy.Address` takes the password out of an address, and the user part unless it goes over ssh; one that a
  `delivery.json` could not hold is left out. What is refused, a run's folder inside the project or another working tree
  of its repository too, is refused before a folder is made, but for a leaf that cannot be cloned from its address; an
  error or an interrupt after that removes the copy. The project's copy is
  the root of its tree because `copy.json` names it (`internal/tree`), whatever `root` says and whatever lies above.
  A child of the kind `umbrella` is a project below. `Make` copies one, with what it lists and at any depth. In the copy a project
  below has its git folder as a real folder `.git` in its own folder, and its leaves theirs in `modules/<name>` of that one
  (`Copy.GitDirIn`). `tree.Resolve` takes such a `.git` only for an umbrella and only in a run's copy: in a checkout, and for a leaf, the git
  folder is the one in `modules/` of the umbrella above, whatever stands at `.git`. In a copy a link or a file in place of
  a folder on the way to such a `.git` is an error, and nothing that is missing is fetched. `copy.json` lists every repository by its path from the
  project, with its `kind` when it is an umbrella and the `umbrella` that lists it when that is not the project itself. A project below
  must be checked out, since what it lists is checked before anything is made.
  The name of a submodule is unique in its own umbrella only, so each command finds a repository of the copy by its path from the project,
  never by that name. The pin of a leaf is the one of its own umbrella in the copy (`runcopy.PinOf`, `Setup.Above`), and its address is
  what the `.gitmodules` of that umbrella says at the start commit, a relative one resolved against the origin of that umbrella
  (`Copy.LeafAddress`, `Copy.AddressIn`). The command for a repository that is not checked out goes to the umbrella that lists it, and
  the outer one comes first. A project below has no entry in `delivery.json`: a run changes no more of it than pointers, and a person moves those after the merge.
- Finds a run by its id (`runcopy.FindRun`; `findRun` in `internal/cli`, which every command with a run id but `ygg run rm`
  asks before it reads the run). A `Place` is the folder that holds the run's `.factory/`, the operator's project and, for a run in a copy, its
  `copy.json`. With no `--project` the copy in `<work>/runs/<run-id>/` comes first, then a run in place in a project at or above the
  current folder (`project.Above`, by the way the folder is named and by its real place); with
  `--project` a run in place there comes first, then a copy whose project it is, links resolved, and a copy of another project
  is refused. `--project` may also be the project's copy itself, as the dashboard gives it. With no `config.yaml`, or one that cannot be
  read, no copy is looked for, and a refusal says why. A folder with a `copy.json` beside it is then refused, since it may be a copy
  and would pass for a project of its own (`maybeCopy`).
  A folder whose run has no records is told apart by `runcopy.NoRun`, for the commands with a run id, `run rm` too: a run that never
  began, whose folder may be deleted; one that a ygg may be starting now, when something changed there in the last hour; and a
  damaged one. It is damaged when it can hold work: a line of a ledger, a ref of the run, a commit that `copy.json` does not know, a
  file that git does not have as it is, a linked working tree, anything beside the copy, or a repository that is gone or cannot be read. A
  run's first branch comes after its `run.json`. `ygg doctor --host` gives no `rm -r` for a damaged one either. While
  `runcopy.Make` works, the same note stands there as `unfinished.json`, without the tips; it is written before the first clone and removed after
  `copy.json`, which counts when both are there. With `unfinished.json` alone the copy was cut off (`lookAtPart`): a repository with no index is
  compared with the start commit that the note names, and files that are missing or empty are no work; one with an index must be as git has it. An
  object in no pack, a log, and what `git gc` or `git maintenance` leaves are of somebody else, since Make leaves none. A folder
  with neither note is damaged, unless it is empty. So is one with a git folder that has no `HEAD`, and one in which the kill cut a file off within its bytes.
  A link to a copy is that copy (`runcopy.Beside`). A folder with no `copy.json` is a copy that was never finished and is passed
  over; a `copy.json` that is not a regular file of at most 16 MB (`tree.ReadNote`, which never waits), does not parse, has
  another version, or names another run or a name that is not plain, is
  refused. A whole copy anywhere else than in its place in the work folder, such as a thawed one, is a run in place.
- Takes no run for a person when it may be a planted one: a session can write an `umbrella.yaml` and a `.factory/runs/<id>` into its
  leaf. With no `--project`, two projects that hold the id, or one below a folder that cannot be looked into, are refused
  (`runcopy.UnsureError`) with both folders and the command with `--project`. Only the projects above the current folder are seen, so
  a planted run whose id no project above holds is not told apart. When the work folder gives no answer (`config.yaml` is missing or
  wrong, or the copy there has no `copy.json`), a run in place that is taken with no `--project` is said in one line on standard error.
- Makes every command that it prints for a person with `shell.Line` (`internal/shell`), and nothing else quotes a word: sh, bash, zsh and fish read it as the words that it
  was made of, a placeholder such as `'<factory.yaml>'` too. With a word that holds a character that does not show there is no command, and a phrase that no shell runs says what to do by hand
  (`shell.LineOr`). `shell.Shown` escapes such a character where it stands in a text and leaves the commands in it as they are.
  `ygg doctor`, the status, `ygg project` and `ygg models` print a text of a session, a repository or the engine through it, so that it stays on the line where it stands.
  `TestEveryPrintedCommandIsALine` reads the texts of the source for one that puts a value into a command itself.
- Prints texts from elsewhere (a session, a model, a repository, the engine) so that they stay below Odin's own lines and a
  terminal acts on nothing in them. `shell.Tell` writes what a command says on both outputs: the line breaks of its format are
  Odin's, and each further line of a value is indented (`shell.Own` marks a text of Odin's own with line breaks). `ygg view metrics`
  shows each value on one line, and `ygg backlog get` indents the body of the item. `TestTheOutputsAreWrittenInOnePlace` names each
  other way to an output that there is. Both outputs
  of `ygg` go through a `shell.Screen`, which escapes control characters and marks that turn the direction of the text, and keeps
  line breaks and tabs. So a path or a name that holds one is shown escaped, such as `\u202e`, in the lists that a program may read
  too (`ygg dashboard workspace list`, `ygg models server`, `ygg models sources`): there is no way to get it unescaped. A log that a
  person asks to see keeps its lines and loses its colours (`shell.Log`). The protocol of `ygg bridge`, and a program that gives a
  credential, write past the Screen. A program whose output a person sees (`npm`, `sudo`) is waited for alone (`runShown`): one
  that it leaves behind does not hold `ygg`. What such a program prints later is lost, and it may end at such a print.
- Prints a command for a run through `State.Command`, on the terminal, in the gate files and on the review page. It names the project
  when the command was given `--project` and the run is in place (`State.CommandProject`, not kept in `run.json`), so what a person
  copies acts on the same run. The evidence of `run report --redact` names none.
- Takes an answer only for the stop that it names (change a-run-that-waits, R1 to R3; `internal/engine/seen.go`,
  `internal/run/seen.go`). Each stop gets a code, the first 8 hex digits of a SHA-256 of the run, the node, the approval point,
  the time of the stop and its revision, and `run.json` (`stop`) records with it, in the same save, the hash of the gate file,
  of each typed output of the nodes since the last gate and of each file they published, and the commit of each leaf.
  `ygg run approve` and `ygg run reject` need `--seen <code>`, which every command printed for the stop has. They check the
  code and what was recorded before a source is asked or anything is sent, and again under the run's lock; a refusal changes
  nothing, names what changed and `ygg view status`, and does not print the code. An answer that leaves the run at the stop
  raises the revision, so the same answer is not taken twice. `ygg run resume` says what changed at a stop, records it anew
  under a new code, and records a stop that an older `ygg` made, which takes no answer before that. It refuses a typed output
  that is not as Odin kept it, a commit in a leaf, and a gate file that is gone, and says to put it back: no later step could
  use the first two, and an answer is bound to the third. The file of `part-done` is written again from `run.json` instead. A
  refused resume switches neither the mode nor the config. `gate_approved` and `gate_rejected`, and each `part_merged` and
  `part_live` line that an answer between two parts writes, hold `seen`: the code, the recorded hashes and the hash of
  what the person gave. `ygg view status` gives the code of a stopped run on a line of its own, `seen:`; for a stop with no record it says instead that it takes no answer yet, and how to record it.
- Delivers a finished run of a copy (`internal/delivery`; the command that ends a run calls it, and `ygg run resume` for a run that is done and not delivered): `Deliver` puts what landed into the
  operator's repositories as the branch `ygg/<run-id>`, and changes no other ref, index, working tree or `FETCH_HEAD` there. A
  leaf's branch is at the leaf's `main` in the copy. The project's is one commit on the start commit (`refs/ygg/<run-id>/umbrella`
  in the copy holds it), with the run's documents and pins: the pointers of the submodules that were there stay at the start
  commit, and `umbrella.yaml` keeps its text but for the top-level entries that changed; where that cannot be, the branch has the run's
  whole file, and the project's entry in `delivery.json` says so. A run that only moved pointers gives the
  project no branch. A repository that the run created is made whole in `<git folder>/ygg-<run-id>` and moved to
  `<git folder>/modules/<name>` in one step; one that is there and is not this run's is left alone, and so is a place inside another git
  folder. (An empty folder that somebody makes there at that very moment is replaced, and git looks in that place only from the
  project's main working tree.) The commits are fetched by id from the copy's git folders that Odin names, over the file protocol alone,
  so nothing that a session wrote in the copy is run and no setting there or of the operator leads elsewhere. A branch
  moves only once the whole history of the commit is in the operator's repository, up to where git itself stops
  there: the edge of one that was shallow, a graft, and what the person's own refs hold, which git takes as whole.
  `delivery.json` in the run's folder says `pending` for every repository before the first branch moves, then `delivered`, or
  the reason; `kept` is a leaf that is not checked out. A branch moves only from where this run left it, and never while a working
  tree has it checked out, rebases it or bisects it. When somebody checks it out at the very moment of the move, or `ygg` cannot
  look for that after the move, the entry is `delivered` and its reason says so and names the old and the new commit. (After a kill
  between the move and that look, nothing says it.) An entry keeps its reason for as long as nothing new lands there.
  `Deliver` can be called again after a stop at any point. It touches a repository only when something landed there since it was
  delivered: until then a branch that the person removed or built on stays as it is, and the entry stays `delivered`; after that a removed branch is made again.
  So `delivered` says that the branch was put there once, not that the commits are still there. `Undelivered` says what is left to deliver and starts no
  program: it reads `delivery.json`, the checkpoints of `run.json`, and, for the project itself, whether the copy's `main` is still
  the commit that `refs/ygg/<run-id>/delivered` names, which `Deliver` sets at its end.
- Delivers a part of a run while the run goes on (`deliverParts` in `internal/engine`, `delivery.DeliverPart`; change changes-across-repositories). In a plan of several
  repositories a part is the tasks of one of them. Between two tasks the engine delivers each part whose tasks are all done or given up,
  except the last one: that and the project's own branch are delivered at the end. A part with a task that was given up stays in the
  copy while another part needs it, and is delivered with what landed when none does. `delivery.json` then has the entries of the
  parts alone, and the end adds the rest. An entry that stays `pending` gives its reason, stops nothing and is tried again after the next task.
  The ledger gets `part_delivered` once the branch is there and before the entry says `delivered`, so after a kill the line can be there twice
  and is never missing. `spec.md` beside `delivery.json` is the published delta, or the proposal of a graph that has no delta.
- Waits before a part of the plan (`internal/engine/parts_wait.go`; change changes-across-repositories). `run.json` has the parts
  in the order in which they are built (`parts`), and it alone says what is merged, what is live and where a part started. Before the
  first task of a part, and after the delivery of the one before it, the walk asks what the part needs (`waitsFor`). A need is
  met by the landed commit or by the merge, as at the plan gate. A task that was given up meets none. While something is missing
  the run stops at `part-done`, in every mode. No later part goes ahead, no task of the waiting part is blocked, and the run has
  no session, no sandbox and no lock. Its pending node is the first one of the part, and the commands take the gate's name
  (`State.WaitsAt`). The gate file, `gates/part-done-<n>.md` for the n-th part, and the output have a line for each part
  that is waited for. It says where the work is and gives the whole command: push the branch (a line of its own, with `ygg run push`), open a pull request and merge it, or
  merge the branch into the default one where there is no `origin`; then `git fetch` in each repository where
  something was merged, then `ygg run approve <run-id> part-done --seen <code>`. The fetch is left out where there is no `origin`. A line of
  its own comes first for a repository that is not checked out any more (`git submodule update --init`, since git would take the
  folder for a part of the project) and for a branch that was deleted (`delivery.BranchGone`; the command puts it back at the landed
  commit). What the plan and a failed delivery say is between quote marks. A given-up task names `ygg run retry`, which ends this wait and no other. A direct requirement in the
  `go.mod` of the waiting repository says that the pin is to be moved there first. `ygg run approve` answers it
  (next item). `ygg run reject` is refused (`rejectPart`): it says what the run waits for, where the delivered and the undelivered work is, and names
  `ygg run rm`. So no run ends with a part that is held back: it stops before the first part that needs it. A part in which nothing
  landed has nothing to merge.
- Starts a part of the plan (`startPart` in `internal/engine/parts_start.go`; change changes-across-repositories, R12). Once a part waits
  for nothing, and before its first task, its leaf in the copy moves to the head of the default branch of the operator's repository, as last
  fetched: Odin fetches that commit by path, writes the leaf's record (base, checkpoint, and the hash of a website's own `design/` there), and moves
  `main` and the run's branch. This holds for the first part too, whose pin can be behind. A run of one part starts at the pin. Then
  Odin looks once more at all that the part waits for, with the `go.mod` of that same commit, and only then writes `start` in `run.json`, with the commits at which the
  part reads its files (`reads`). A start that was stopped has no `start` and is made again, from what is fetched by then. A copy in which the run already has
  a commit or a change of its own is refused with its folder, never overwritten. The first `task_started` of the part and the output name the commit and
  the branch that it is the head of (`from`), and say "as last fetched", since Odin fetches nothing from an origin and the first part has no stop that asks for it. A part whose own repository cannot give
  a commit, because it is not checked out or its default branch lacks the pin, waits at `part-done` with the command. When origin renamed that branch and a fetch pruned the old one, the command is `git remote set-head origin --auto`. A part is delivered on top of its start, and one with no
  `start` delivers nothing. The pointer in the copy follows at the first landing. A run that works in the project itself takes no plan of several parts.
- Shows the parts (`delivery.Parts`; R14): to do, waiting, building, delivered or merged, in the order in which they are built. `ygg view status` and
  `ygg.run-view/v1` (`parts`) both take it, and it asks no repository. The lines of the gate stand in `run.json` (`waits` of the part that waits), as last looked at, and
  go when the wait ends. A `ygg run resume` at the stop looks for the merge as an approval does, also before the first one, and saves the lines that are new; one that finds nothing new changes nothing. `delivery.WaitsOf` names the gate file for a run of an older ygg, which has none on record.
  When `delivery.json` cannot be read the view has no `parts`, and the status says why. The status prints the shortest form of each first, what to merge and the command, and then the lines whole; the text of
  `run report --redact` has the states alone, since the lines name folders, and the folders of the project, of the run's copy, of the home, and of the config, the realms, the graphs, the libraries and the private skills are `[REDACTED]` in all of it (`foldersOf`). That a run is stuck
  comes before its parts, whose lines name the command that is refused, and the evidence says it with no reason. A part that was built on the landed commit of another (`on`, written with its start) names
  that one as the first to merge, until it is merged. The check of the view refuses a part that waits with no line.
  The run page shows the parts, and at the stop each line with its command alone (`YggRun.step` in `runpage/run.js` takes it from the end of the line, after the first `run:`
  outside quote marks; `TestTheRunPageHasTheCommandOfEachLine` holds it to the lines that `ygg` writes).
- Gives a session `merged_files` (`withMergedFiles`; R13): the `files` that the part of its task needs, as they were at the merged commit, whatever
  came after it. They are in `.ygg-inputs/merged_files/<repository>/<path>`, each once, with the repository and the commit in the prompt, and go after the
  session as `api_contract` does. A part that needs none gets that word. Before the part starts each must be a regular file at that commit, and all of them at most 4 MiB together,
  else the run waits at `part-done` with the path. A later commit that mends it is given with `--merged`.
  A session that writes a public repository can read files of a private one this way, so the plan gate says it for each such need, with the
  files (`partsSection`, `Setup.VisibilityOf`).
- Says what goes from a private repository to a public one, and refuses none of it (`internal/engine/private.go`, `internal/private`). In a public project
  the plan gate lists every document of the run so far that names a private repository of the tree. Another gate lists the documents that it decides on
  when one of them names a repository that no document before it named. A name that the project's own `umbrella.yaml` and `.gitmodules` show is no news to who reads the project: a gate has one
  short line for all of these, with no section and no advice, and neither the ledger nor the status has it (`Names.Split`).
  A publish node commits its documents in the copy that the run works in, and in `voluspa/change` those of the plan stand there before the plan gate. No node pushes: the one push of `ygg` is
  `ygg run push`, which a person gives, so each gate comes before anything is in a public repository. A rejection does not undo a commit. It adds one, and the branch
  that a person pushes has both, which the gate says of documents that are committed already. A document that Odin cannot read again for this is said to be unknown.
  The plan gate also says which session of a public repository gets the `api_contract` of a private one, in the words that it has for `merged_files`, also when the project lists both.
  A name is the path from the project, `owner/name`, the name in the address, or the name of the submodule, as a whole word. A bare name does not count when it is an everyday word
  such as `api` (`everyday`) or a public repository has it too. An umbrella that cannot be read counts as private.
  A name with a dot, such as `.github` or `acme.dev`, counts only so too: a folder and a site have such names. The names of the project's folder and of its address can stand before
  a path, as in `/work/company/repos/api`. Not found is a name that is written in another way: in parts, with other signs or a line break in it, short for the whole one, or in a picture.
  What a session writes in a public leaf is not searched. The line on what it reads says so, and that a person has to look at the change before the push.
  `run.json` keeps the sentences (`private`): of a document from its publication on, and of what a session reads where a gate passed with no person.
  `ygg view status` prints them. The report, the ledger lines `docs_published` and `gate_auto_passed`, and the evidence of `--redact` have the number alone, the second with the gate file:
  a session of the retrospective reads the ledger, the run page shows it, and the others can be passed on.
  None of this fails a run. Names that cannot be read, as with a broken `.gitmodules`, give a sentence that Odin can't tell. In a project that is not public no file is read for the names of
  documents, and in one with no public leaf nothing is looked at.
  `ygg run report`, the lines of a delivery and `ygg run push` say it of the report and of `spec.md`, which a person puts into a public repository.
  A project with nothing private gets no word of this anywhere.
- Keeps what a run started with (`internal/run/kept.go`; change changes-across-repositories, T022): each realm, the skills that the graph names, as a
  session gets them, and a graph given as a folder, in `<run>/kept/`. A library graph is in `<run>/process/`. The run reads the copies from its
  first session on, and every open checks them by the hashes in `run.json`: a changed file, a link and an extra file are refused. A copy is made
  in `<run>/kept.part` and renamed, so a kill leaves a whole one or none. What is recorded and not kept is read from its source if that still has the recorded hash, and is then kept:
  a run of an older `ygg`, or a realm that joined just now. `run.json` names the sources. `approve`, `retry`, `resume` and `ygg view status` say what moved on.
- Keeps no guard old (`internal/run/keptguards.go`, `internal/run/newrun.go`): what a run kept is compared with what a new run would take now, at each open and for the status of a
  run that waits. What may differ is a closed list (`mayDiffer`, `mayBeGone`, `mayBeNew`, `mayBeFewer`, `fileMayDiffer`), and one function has it for a realm, a plain graph and a library graph
  (`taken.guardsThatDiffer`), and for the project's pins (`differences`). Everything else stops the run, a field that gungnir adds and a file that nobody thought of too. These may differ:
  versions; the prompts, a reviewer's too, and the skills that a stage names; the limits of turns, tokens and time; fewer hosts; a
  stage or an approval point that a new run would not have; and a repository that the project has since, until the run has it too. The run says what it goes on with. Every file of a template counts, its prose too: a check can look
  for it. The realm's `templates/starter/` and the folder of `product.start` are templates, and `settings` and `services.*.local` (`asTemplate`) count as one, since only the starter reads them, for the project's `compose.yaml`.
  None of that is compared once the run is sure to write none: it is past its first stage, its graph has no `init` stage, which writes them each time that it runs, and every leaf is there (`makesNoRepository`).
- Says nothing when only a realm's own files differ (`internal/run/unread.go`): those at its top, in `docs/` and in `.github/`, and its `.ygg/guardrails/hierarchy.yaml`, which no run reads (`TestARunTakesNothingFromARealmsOwnFiles` in `internal/engine`). `pack.yaml` is none
  of them, nor is a file or a folder that `pack.yaml` or the graph names, one in a folder with something that a run reads (an image, a template, a prompt, a graph), or one that a file of such a folder leads to with a `..` in a
  path; nor is `.gitattributes`, by which git writes the files that an image is made from. So a pack with its graph, its image or its start at the top has none. Any word counts as a name, that of a check too: where a check is called `docs`, `docs/` stops a run, which errs on the safe side. A folder that nobody listed counts, and a link is refused as everywhere in a realm. These files stay in the realm's hash: a run with no copy stops at any
  changed byte, and the metrics count such a run and a new one as two setups.
- Looks for a new run's sources where the config names them now (`newRun.source`): a realm, and a graph that was named. When the config names none of that name any more, it compares the folder that the run took
  it from, and says so. It says so too for a graph of a run of an older `ygg`, which did not record whether it was named. A graph that was given as a folder is that folder. A realm with changes that are not committed is compared as it
  is on disk (`realm.LoadOnDisk`), and the run says that a new run refuses it. A source that can't be read stops the run.
- Reads the project's pins once (`newRun.pins`), for a run in a copy: `umbrella.yaml` in the last commit of the branch that the run started from, or in the commit of `--from` when that named no branch (`branch` and `start` of
  `copy.json`). All of the file counts but the versions and one more repository, and for a library graph the libraries. It is compared with that of the start, so a run that nobody updated never stops, and a pin that the run's own copy has too is none that differs. When the branch is gone, `HEAD` is read, and the refusal says so. A run in place reads its own pins at each open and refuses there.
- Does the same for each umbrella below the project (`newRun.pinsBelow`): its `umbrella.yaml` at the commit that the umbrella above pins, in the run's copy for the start and in the operator's
  checkout for now. A refusal names the umbrella and its file. A graph or a library that such an umbrella pins does not count, since a run takes both from the project. A commit that the operator's checkout lacks stops the run, with the fetch to give.
- Makes a library graph again to compare it (`newRun.libraryGraph`), with the config, the `--set` values and the `--library` folders of the run (`set`, `local_libraries` in `run.json`) and those pins. A library that the config
  does not name, or that lacks the commit of the run, and a graph that can't be made, stop the run.
  The agent and the model that the graph chooses for a step are no guard, and have a refusal of their own: it names each
  step with what it was and is, and the ways on, which are the old graph, a new run, or a choice under `replace`. A role
  that `replace` has for the graph is not compared.
- Ends each refusal with the way back: `git checkout --detach` at the commit that `run.json` has, for a realm that is the top of its repository; `git restore --source <commit> -- .` for one that is a folder in
  it, so the rest stays; for a folder without git a copy from `kept/`, with the newer folder set aside; `ygg library pin` for a library that the project pins. Where there are changes that are not committed it gives no command.
- Compares nothing for a run that is done, or that is opened only to be read (`newRun.over`): no stage uses it any more. A run that waits is compared as above. So is a run that is done when it gave up a task: `ygg view status` says when `ygg run retry` is refused (`RetryRefused`). Guardrails and the hierarchy are read from the repositories'
  commits, and the gates, the caps and the sandbox's settings from the config, at each open.
- Gives nothing of `kept/` out: it can have skills of a private folder. No sandbox mounts it, and no export, report, page, delivery or fixture has it.
- Takes a person's answer at `part-done` (`engine.ApprovePart`; change changes-across-repositories, R9). It takes a note, and refuses
  decisions and answers, which no stage would read. It reads the plan through the check of its hash and
  refuses when `run.json` has other parts. It tries a failed delivery again, and looks for each merge that the waiting part needs with
  `delivery.FindMerge`, in what the person fetched. `--merged <repository>=<commit>` names the last commit of
  the change when `ygg` cannot tell it, and says that the plan still holds. `delivery.NamedMerge` takes only an id on the first-parent
  line of the default branch after the base. What git says goes before the word: a name is refused when the default branch does not have
  the work now, or when the merge was found and is later. Where nobody can tell, a warning says that the named commit has no change in
  the files of the part, or which of them are there as they were at the base. Another name replaces the recorded merge until the waiting part begins, and what was live goes. A merge, found or named, counts while the default branch has the work as last fetched
  (`runclean.HasWork`, the rule by which `ygg run rm` tells that work was merged). That is asked again each time until the waiting part begins, so a
  later revert makes the run wait, and what was live goes with the merge. When the `go.mod` of the waiting repository requires the merged module, its
  version, in the default branch as last fetched, must name a commit that has the work; a `replace` of that module is not judged, and a line says so.
  `--live <repository>` is the person's word that what the plan asks of that part is live. It is refused before the merge, and for a
  repository of which the waiting part asks nothing. The command that the gate prints has `--part` with the waiting part, so that the
  same command given again does not answer the next stop. The word is kept with the waiting part for each text that was asked, so it answers
  no need of a later part, and another text is asked again.
  A refused answer records nothing of itself, and the gate file is written again when a delivery changed. Each word that is taken is said
  back in the output. With something still missing, what was found is saved, the ledger gets `part_merged` and
  `part_live`, but no `gate_approved`, the exit code is 3, and the person's note is kept with the time in the `tries` of the
  waiting part and in the gate file. From then on the lines of the gate say what the look for the merge found: the
  commits that may be it, the command that shows the difference, the parts built on the landed commit, and `--merged`. When later
  commits changed files of the part (`delivery.Since`), the output has a warning at each approval until the waiting part begins, and the run goes on. The login name is in the ledger alone, on
  `gate_approved`, `part_live` and a `part_merged` that a person named.
- Finishes a delivery with `ygg run resume` (`internal/cli/deliver.go`). The command looks at `run.json` and `delivery.Undelivered` before
  it reads a config, sends a tracker update that waits or opens the run, so nothing but the copy and the operator's repositories
  can stop it. It takes the run's lock, looks again, calls `Deliver` alone, and gives the run an end line in the index when its last
  line there is none. It names `ygg run report` for a tracker update that is kept, since sending one needs the config and a credential.
  After a delivery that failed, `delivery.CheckCopy` reads all objects that the run added, and only then `ygg` says that nothing is lost.
  `delivery.OnBranch` tells an entry of an earlier delivery whose branch is gone or was built on. `reportDone` prints what became of the work, and is the one place that gives the exit code of a delivery. The status,
  `doctor` and the lists (`runview.Reader.Work` is the work folder that they look for copies in) ask `Undelivered` too, and
  say nothing while a ygg holds the run's lock, since that one may be delivering. The status of `run report --redact` leaves the reasons
  out: they name folders.
- Pushes with `ygg run push` alone (`internal/cli/push.go`, `internal/delivery/push.go`). `git.PushAsOperator` is the one host git with the
  operator's own settings: it takes the variables that `git rev-parse --local-env-vars` lists, and `GIT_NAMESPACE`, out of the environment, switches every hook
  off, and pushes one commit to `refs/heads/ygg/<run-id>`, without force, tags or submodules. `TestOnlyPushUsesTheOperatorsSettings` fails when another function starts `git` itself.
  It pushes the commit by its id, so a branch that moves while git asks for a password changes nothing. `OpenPush` refuses before
  any push, with the run's lock held: it compares each `git_dir` of `delivery.json` with the one that Odin works out from `copy.json`, and reads the
  ledgers of the run and of the runs in place, in the project and in each project below, for a session with no sandbox; a ledger that cannot be read counts as one. Each stretch of a ledger, from `run_started`, `run_resumed` or `config_changed` to the next, needs a `sandbox_up` of its own when it has a session, or a `run_failed` or a stop at `policy-violation` that says that the sandbox did not start (`run.SandboxNotStarted`). `Push.Do` then goes on whatever becomes of one repository. A
  repository is pushed when its branch is still where the delivery put it. A `kept` leaf goes through a new bare repository in `<work>/push/`
  (`runcopy.PushFolder`), into which Odin's own git fetches the commit from the copy, to `Copy.LeafAddress`: the address in `.gitmodules` of the start commit, judged by `git.CheckURL`
  and with no password or token. Before that, the commit must be on the copy's `main` or be the `landed` of `run.json`, the copy's repository must hold no `objects/info/alternates`, no `commondir` and no symbolic link in `objects`, and the commit must come from the one where the run, or the leaf's part, started. The project waits while its branch has a submodule that the start commit lacks. Each push that arrived is written
  into `delivery.json` at once (`pushed`, `pushed_at`), so after a kill the next one repeats at most a push that changes nothing. The remote is never asked what it has. What it prints is
  cut to 200 lines, loses the user part of an address over http, and never stands on a line of `ygg`.
- Lists the runs of a project (`runcopy.RunsOf`): those in place in it and those of every copy whose `copy.json` names it, links
  resolved, in the order of their ids. The range of `view metrics`, `view board`, `run rm` and `run clean` with `--project`,
  `run report --redact` with no id, `graph` and `doctor` read it (`projectRuns` in `internal/cli`). A `copy.json` that cannot be
  read, or a link in place of a copy, is one warning with its path. An id that is in place and in a copy is there twice:
  the range and the board then show the folder of each, and `graph` says that its page shows the one in place. `run clean --workspace`
  reads it for each project of the index, the operator's for a run in a copy, and says which indexed run it leaves alone because
  its copy is not in the work folder. The sweep of `run rm` reads one folder's own runs, since the index names each copy's folder.
- Leaves what the engine holds of an id alone when any run of that id is live: a container's labels name the id and no
  project. Besides the runs of the project it asks the locks of the copy `<work>/runs/<run-id>`, whichever project that is of,
  of the project of that copy, and of each folder that the run index holds for the id (`lockedElsewhere` in `internal/cli`). A
  copy or an index that cannot be read counts as one that may be live. A run in place in another project that the index does not
  hold cannot be found, so its containers are not protected.
- Names the operator's project, and never the copy, in what outlives a run. A line of the run index (`internal/runindex`) has
  `project` for a run in a copy, beside `dir`, and its organisation, umbrella and product are read in that project; a line with
  no `project` is of a run in place (`Ref.OperatorProject`), while `ProjectOf(dir)` stays the folder that holds the records.
  `dashboard workspace reindex` takes it from `copy.json` (`runcopy.At`), and adds no line for a copy whose `copy.json` cannot
  be read, or that is not known for one because the work folder is not (`maybeCopy`), since a line stays once it is there. The spend journal has the project too (`run.Options.Operator`,
  `run.WithOperator`). The tracker's entry and its token are those of the project, also when the entry names its folder; an update
  that is kept lies in the run's folder. A config anywhere in `<work>/runs/` is refused for the tracker, as one inside the project is. A link there to a config outside is
  judged by the file it leads to, and taken.
- Removes a run in a copy with its whole copy (`internal/runclean/copy.go`), and only one that is certainly the run's:
  `<work>/runs/<run-id>` of the work folder of `config.yaml`, each folder from `runs/` to the project's copy a real one, and a
  `copy.json` of that run and name. The plan checks it, and the removal does twice more, the last time with the run's lock and the
  copy's runs lock held. Anything else beside the project's copy and `copy.json` refuses it. A project folder in `runs/<run-id>/` of
  another work folder, or with no work folder known, is refused too, with or without a `copy.json`. The removal goes through an `os.Root` of `runs/`, so a link in the copy goes and is never followed,
  and in an order that lets the same command, with `--discard-unpushed`, end a removal that stopped halfway: the project's files, `.factory` but for the
  run's `run.json`, that, and `copy.json`. Before it, `ygg-<run-id>` goes from the operator's git folder, the rest of a killed delivery.
- Keeps a copy that holds what is nowhere else, unless `--discard-unpushed` is given (`internal/runclean/only.go`), looked at in the
  plan and again with the locks held. In each repository of the copy, those that the run made and the leaves of a leaf too, every ref
  and `HEAD` is counted against the start and tips of `copy.json`, the branches, tags and remote-tracking refs of the operator's
  repository (its objects borrowed for that one command) and the recorded push. The commits of the project's own `main` mix documents
  with moves of pointers, so the tree that its branch would get (`delivery.UmbrellaTree`) is compared with that of the start and of
  the delivered commit; a ref behind that `main` is counted as if `main` did not have it, since a later commit may have removed its files.
  In a project below, a commit with which the run moved pointers is no work (`isMove`, `internal/runclean/moves.go`). It has one parent and
  changes nothing but pins of leaves that the copy has there, and the run's records name it: a `pointer_moved` line of the ledger has the
  commit, or it is one move to the commit that `run.json` has as landed, with the message that `ygg` writes. Each commit is judged by itself,
  and every other one is work. An annotated tag on such a commit has words of a person, and keeps the copy.
  A commit that is in none of these is held all the same when it was squash-merged (`internal/runclean/squash.go`): `git merge-tree
  --write-tree` of the operator's default branch (`runcopy.DefaultRefs`: the local branch and the one last fetched) and the commit
  ends clean and gives the very tree of that branch. When one of the two is an ancestor of the other, the newer alone is asked,
  since it knows of a revert; when they have diverged, both must hold it, and the message says to merge or rebase. When a branch does not
  hold it as it stands, its earlier commits are asked in the same way (`merger.heldOnce`): the newest 1000 since the merge base, along the first parents, that touch a path of the
  work, from the newest back. The first that holds it is named in `Decision.Notes`, unless the work was taken back after it (`merger.tookBack`): in any commit since, those of side
  branches too, a file of the work got a content or a mode again that it had between the merge base and that commit, or was deleted, or a merge
  took it as it is in a parent that does not have that commit, and not as in one that has it (`merger.mergedAway`). The files go by the run's
  names: one that the branch had renamed by then is not followed, and the answer is no. By decision a part that was taken back
  inside a file counts as a later edit, and so does a commit that takes a file back and edits it, or a squash of an older side branch that brings that branch's file: it is in the history of the branch. These looks have 10 seconds for all the
  runs of a plan (`Look`), and as much when it is applied; when they are over, `ygg` cannot tell, and the copy stays. The commit of the branch, its folders and the files of the work are read in the operator's repository alone,
  without the objects of the copy (`merger.readable`). No file
  may be lost on the way: one that a commit of the run added and a later one took away, with a content that is in no file of the run's
  last commit or of the merge base, is in no main; the message names it. An
  earlier version of a file that is changed or taken back later goes with the commits. A
  conflict, another tree, no commit in common, more than one merge base, an error and a default branch that cannot be told are all no.
  It runs in an empty repository in a temporary folder that borrows the objects of both, so no config, attribute or merge driver of
  either counts. The commits themselves go, and `Decision.Notes` says so in the plan and on the page. Commits that change nothing in the
  end go too, and are not called squash-merged.
  Then come the files that `git status` names, and what it does not say: files that a flag of the index hides from it, files in the
  folder of a submodule that is no repository the look knows, a `.git` that is a folder, linked working trees, and a rebase or a merge that has not ended, for which git may have set changes aside. Last,
  what `delivery.Undelivered` says. All of it is one refusal, and what cannot be told is a line of it. The look
  writes in a temporary folder alone, and runs no filter, hook or monitor that the copy's config names.
  It has limits. A change that the operator's branch holds by chance, or through other commits, passes for a squash merge. It does not name a commit that only a reflog holds, the message of an annotated tag whose commit is held, or a file
  that git ignores, by `info/exclude` of the copy too: a repository inside the copy that git ignores, and a person's own file under
  `.factory/`, are such files. A changed file mode is not seen where `core.fileMode` is off. A repository that the run created gets an
  `origin` with the address and no `origin/HEAD`, so its default branch is not known and no squash merge is found there; a recorded push holds the work. A repository of the operator that is shallow may lack the history of a
  commit that it holds. A push that `delivery.json` records is believed, and the remote is not asked. An editor that writes
  into the copy after the second look loses what it wrote.
- Looks for what this user may not remove before it removes anything (`internal/runclean/stuck.go`): in the plan, before the containers are swept, and
  last with the locks held. The kernel's answer for each folder with something in it tells (`access(2)`, and the owners where the sticky bit is set), not the owner alone; one that cannot be
  listed counts. The refusal names the topmost of them, and gives `podman unshare rm -rf` for them only when `Request.Left` lists no container of the run
  (`command.containersOf` asks the run's engine by the labels alone, whoever holds the run; at level `clone` a container of a run whose folder is nowhere that ygg knows counts too, and it and a gateway whose name ygg did not give are named as a person's to remove, since `ygg run clean` leaves them; the dashboard does not ask). There is no command for a path with a character that does not show (`shell.Copyable`), and none for a folder that holds a run's records,
  without which the next try would not find the run. A folder outside `.factory/` that cannot be listed can hold work, so the command that lists it comes first. A folder that changes after the last look still stops a removal halfway; the error names the folders by the same rules.
- Takes a run's lock only in the run's own folder, each folder above it a real one, and only a lock file with one name, since it writes into it. Level `forget` goes on without the lock of any other run, once the run is seen not to run.
- Follows no symlink when it removes a run in place, a copy or a clone: each folder on the way is opened as an `os.Root` once it is seen
  to be a real one, and everything below goes through it, so a link there goes as a link, also one that is put there meanwhile. A
  link directly in the run's folder is refused (`linkedRecord`), in the plan and again with the locks held: `ygg` writes its records there before the folder goes.
- Removes no folder with a mount in it (`internal/runclean/mounts.go`), of a run in place, a copy or a clone: the files behind a
  bind mount lie elsewhere and would go too. The kernel's list of mounts tells, in the plan and again with the locks held; one
  that cannot be read refuses the removal.
- Surveys the copies for `doctor --host` (`runcopy.Look`): a count and the bytes, what a killed `ygg` left in `runs/` and `push/`
  that nothing changed for a day, and folders that can hold work and that no command can use. In `runs/` it looks only at folders
  whose name is a run id. `doctor` prints an `rm -r` only for those, and for a folder in `push/` whose name `ygg run push` gave (`runcopy.IsPushFolder`). It removes nothing.
- Finds the merge of a delivered change in what the operator last fetched (`internal/delivery`, `delivery.FindMerge`; no
  command uses it yet). It reads the default branch of `origin` as the remote-tracking ref has it, never the local
  branch of that name, or `main` in a repository with no remote (`runcopy.Fetched`), and looks at the newest 1,000
  commits of its first-parent line. A merge commit or a squash has the files that `git merge-tree --write-tree` gives for
  the landed commit and the commit's first parent; a rebase has them commit by commit; a fast-forward is the landed
  commit. A squash, a merge commit and a rebase of one commit must also change as many lines of each file as the
  change does: otherwise the last commit of an altered rebase would pass. That does not tell a squash from a step
  of an altered rebase when commits of the change undo each other. So a squash that comes after a commit on a file that
  several commits of the change have changed is not taken for the merge, and is listed, also when it is a clean one; so
  is any squash of a change with an empty commit. A merge commit is taken there only when the landed commit is in its
  history. Each commit of a rebase must change as many lines, and the same modes, as its own commit of the change. The
  history cannot tell an alteration from the work of others when a reviewer commits something more by itself before the
  squash, or renames the file of a step that is undone. And there is a wrong yes when the default branch renamed a
  folder in which an undone step adds a file, and the change was rebased by hand and altered. So a merge with a further commit, or one with
  a conflict solved by hand, is not found, and the answer lists the commits that may be it, those on
  the files of the change first and then those on files that only its steps changed, with a `git diff` command
  that shows the difference; a squash into a file that was renamed meanwhile is listed too, and not found. It is an error,
  and never a "no", when git cannot make a merge, when there are more than 1,000 commits and the merge is in none of
  them, when the part changes no file, and when a partial clone lacks an object. The command names no file, or is left
  out, when a name holds what a terminal would not show. After a rebase or a fast-forward, later commits on the same files, and what the branch of
  the run has of its own or shares with the default branch after the merge, are to be asked about; after a squash or a merge commit, later commits on the same files are
  only a warning. The commands run in an empty bare repository in a temporary folder, with the operator's objects as its
  alternates, so no config, attribute, merge driver or hook of the operator counts and nothing is written in their
  repository, but for the time of an object that git would have written and finds there. They may not use the
  network (`git.NoFetchEnv`). `git merge-tree --write-tree` came with git 2.38: `ygg doctor --host` is an ERROR with an older one
  (`git.CheckMergeTree`), and a run of a graph whose `tasks` node has `parts: true` is refused with it (exit code 2).
  `runcopy.Make` refuses it too, before it makes a folder. A graph with such a node is refused as well, here and in the
  check of a graph alone, when no plan gate stands between it and the `foreach` that builds the tasks, or when another
  `tasks` node has no `parts: true` (`checkPartsGate`).
- Keeps the records of a run in the project that it works in: a commit that holds `.factory` as anything but a folder, or a link or a
  repository in it, is refused (`run.CheckRecords`), the start commit before a copy is made and `HEAD` for a run in place. In place, a link that git
  does not have may lead out of the project, and not to another place in it.
- Writes no address of an endpoint into a line (`address.go`): when a session fails, the endpoint's URL, its host with the
  port and its host alone are cut out of the words that it failed with. The loopback host alone stays, since many texts
  name this machine. The words of a session that succeeded, and its transcript, are not changed.
- Counts the budget caps. The dollar caps count `Usage.BilledUSD`, which the engine sets for a session at a `paid` endpoint
  (`withCost`), and not the session's cost figure: a subscription's sessions have a figure and bill nothing. The name of
  a model decides nothing.
- Adds up what a session cost (`money.go`; change model-endpoints, R29). Claude Code's own figure stays. At any other
  endpoint it is the sum over the requests that the gateway reported, and the cost that the program printed is in no sum:
  - At `openrouter` a request costs what was reported, and its tokens at the price of the entry when no cost was. At an
    endpoint of the operator's own it is always the tokens at that price, so a server that reports a cost of 0 switches off
    no cap. An endpoint that is not paid shows what the session would have cost, when its entry has a price.
  - Without these figures the request counts one token for each byte, up to the entry's `context`, and the answer the
    entry's `output`. This is nearly always too high. It holds for an answer that began with a 2xx, also one that was cut,
    and for a connection that broke before a status. A server that reports 0 tokens has reported none.
  - An error status costs nothing, unless the provider reports a cost. So does a request that was never sent.
  - When the gateway ended while the session ran, or gave no report, a request can be missing. The larger counts then: the
    reports, or the tokens that the program printed at the entry's price. One request more is counted as an estimate, as
    large as the largest of the session, since neither of the two has a request that was open at that moment. Whether one
    was, and whether there were more, `ygg` cannot know. The ledger (`budget_warning`) and the terminal say it once for each
    such session, with the endpoint and, where it is paid, the dollars, and a cap in dollars that stops the run says how much this run counted so.
  - All but a reported cost marks the session as an estimate. What was billed has a mark of its own
    (`Usage.BilledEstimated`): a sum that a provider reported is no estimate because of another cost beside it. The spend
    journal does not hold that mark, which an older `ygg` would refuse; an entry is of one place, so its cost says it.
  - The tokens of a session are those that the gateway reported when they are more than the program said: at a server that is
    not paid, the caps in tokens are the only ones. The turns stay the program's. `max_tokens` of a node counts what the
    program says while it runs.
  - A `ygg` that is killed while a session runs counts nothing of that session. The run's `gateway.jsonl` has its requests.
  - The gateway's own request after a 401 is counted with the session whose report has it, at the price of the model that it was
    sent for, and on top of the larger of the two. Each small request before the first session is an entry of the spend journal,
    `small-requests`, and a line of the ledger, `small_request`: the agent, the model, the place and the effort, the tokens and
    dollars of all its tries, and how it ended, as `passed`, a status or a word of the schema, never a server's words. They
    count, and `run.json` is saved, before any session goes on. When they reach a cap, no session starts, also none that waited beside the first. One with no figures
    counts its size and the 16 tokens of answer that it asks for at most. An error status costs nothing here too.
- Walks the graph and runs exec, agent, loop, gate and grade nodes; checkpoints runs and resumes them. A
  loop node is Jormungandr's loop with Odin's steps: sessions, checks, ledger lines and `run.json`.
- Loads the graph pack and the realm leaves (change realm-leaf-naming, Voluspa): `--graph` names the
  graph pack, found in `graphs.dir` of `factory.yaml` or given as a path. The pack holds the graph and its
  prompts and no recipe. Each leaf runs with the realm the project pins for it in `umbrella.yaml`, and
  the realm of a leaf comes from that pin alone. The first run of a project writes the graph pin, a
  top-level `graph:` and `graph_version:` in `umbrella.yaml`; a later run of another graph or version is
  refused. A project that still pins a realm at the top is refused, with the way to pin a graph. Each
  realm loads once, at the pinned version, and two pins that disagree stop the run before any sandbox
  comes up. `run.json` (schema `ygg.run/v3`) records the graph pack and every realm with a hash of what
  a run could read, and a resume refuses a pack or a realm that changed. A run of schema `ygg.run/v2`,
  which a realm led, is refused by `resume` and `status`; `ygg doctor` reports it as a WARN, and its
  folder can go. A pack or realm that is a subfolder of a repo is hashed from its committed files.
- Reads `run.json` by intent (change run-state-readers). A caller that may save it (`resume`, `approve`,
  `reject`, `retry`, `score`, the bridge's export) uses `run.LoadState`, which refuses a field this build does not
  know with `run.ErrNewerRun`: the words name the fields and ask for a newer ygg, and nothing is saved. A caller
  that only reads it (`status`, `report`, `doctor`, the tracker, the bridge's spend, the UI review page and the run
  view) uses `run.LoadStateToRead`, which reads the fields it knows and names the others in `State.Unknown`;
  `ygg doctor` reports such a run as a WARN.
- Judges a leaf by the umbrella that lists it (change changes-across-repositories, R18). A project may list projects of its own, as a
  company lists its products. `Setup.UmbrellaOf` finds the umbrella of a repository, which a run names by its path from the project. The leaf's realm, what it
  consumes, its services and its runtime realm are what that umbrella says, and never those of the one above. A part of a plan
  may need any other part, also one of another umbrella. The merge meets such a need, since `consumes` holds inside one umbrella. One version of a realm serves
  the whole tree: two are refused before a session, with the file of each pin. An umbrella that is not checked out is refused with
  the command that checks it out, since nobody can say what it lists (`findBelow`). A repository that the tree lists at two paths is refused
  too, with both: else the path that a plan names would choose what judges it (`listedOnce`). Two entries are one repository when an
  address of the one, in `.gitmodules` or as the origin of its git folder, is that of the other (`tree.Address`). Scheme, password, letter case,
  `.git` and a slash at the end tell nothing. Two ports of one scheme tell two repositories apart, and so do two queries, and two ssh users where the path is from the
  user's home. A host that only the machine's ssh or git settings rename is not seen. The refusal gives the two paths and no address, which can hold a password.
  Two branches of one repository as two submodules are refused as well: a run has one branch, `ygg/<run-id>`, in a repository, and both would land on it. A run
  that makes no copy, with `--disposable-clone` or under `ygg bridge`, is refused in a project whose umbrella lists another (`noProjectBelow`):
  it delivers nothing, so its commits would stay in the repositories of that one.
- Loads the project's runtime realm (change gallery-runtime, spec §9.4): a realm with no leaf that names
  services and the needs they provide (`provides`), pinned once per project as `runtime` and
  `runtime_version` in `umbrella.yaml`. The spec stage names it under `runtime` in `docs/leaves.yaml`, and
  `init` loads it and records the pin in the commit that records the first leaf it creates (or in a
  commit of its own when every leaf is there); a later leaves file names the same pin or none. A build
  realm's pack lists the services its leaves need (`needs`: `postgres`, `s3`); a pack may give a leaf two shapes
  (`leaf.standalone`), and the leaf's `consumes` selects the shape (consuming nothing is standalone). A need with no provider, or
  any need in a project with no runtime realm, stops the run before any leaf is created or any leaf
  sandbox starts (`run.Setup.CheckNeeds`, with the message of `services.Provider`, where acceptance is
  checked: at prepare and in `init`); the `tasks` node that reads the leaves file (`ready`) checks it too,
  and fails without going back to the planner. The message names the need, the realm, and `runtime` in `docs/leaves.yaml`.
  A runtime realm's pack may name a product start (`product.start`, a file of the realm). `init` then writes
  it as `start.sh` at the project's root, mode 0755, in a commit of its own, and adds `.data/` to the
  project's `.gitignore`; a `start.sh` that differs is replaced in a new commit, one that matches adds none,
  and a project with no product start keeps its own `start.sh`.
  `init` makes each leaf in the shape its `consumes` selects, from the matching template. Once the leaves exist, `init` also writes the runtime realm's starter files at the project's root with the code
  of `ygg project init` (below): `compose.yaml`, `Makefile`, `.env.example` and `.devcontainer/devcontainer.json`, in
  one commit, `ygg init: write the starter files of the runtime realm <name> <version>`. It writes only a missing
  file, so a project's own `compose.yaml` stays byte for byte, and never the leaves' files (a leaf it creates has
  them from its realm's template). It merges the template's `.gitignore` into the project's instead, adding each
  line it lacks (`.env`, `.data/`) in a commit per line. A project with no runtime realm, or whose runtime realm
  has no `templates/starter/`, gets none; a resumed `init` commits a file it wrote and did not commit, and adds no
  commit otherwise. A file the project's `.gitignore` ignores is written and not committed. What the render needs
  of the leaves is checked before any leaf is created, next to the needs: when the runtime realm ships starter
  files, every leaf of the leaves file and of the umbrella must pin a realm whose recipe has `leaf.make` and whose
  leaf template holds a `Containerfile`, and must have a dev container with an `image` (its realm template's for a
  leaf init creates, its own for a leaf the project has checked out). Init refuses otherwise, naming each leaf, its
  realm and what it lacks, and creates nothing. Only a leaf the project has and had not checked out is read after
  the leaves exist; a refusal there fails the node, and a resume finishes once the cause is fixed.
- Renders a product's starter files with `ygg project init [--replace] [--dry-run] [<umbrella>]` (change
  product-starter-files, package `internal/starter`). It needs no run: it reads `umbrella.yaml`, loads the realms
  it pins from `factory.yaml`'s `realms.dir` at the pinned versions (the runtime realm and each leaf's), and builds
  Gungnir's `starter.Model`: the runtime realm's services with their `local` blocks; per leaf its compose service
  (the folder's last element), its realm's `leaf.make`, the `image` of its `.devcontainer/devcontainer.json`, the
  services its realm needs, the leaves it consumes, and its realm's `settings` resolved. A setting wired from a
  need takes the providing service's name and first port; one wired from a consumed leaf takes the leaf of that
  folder name in its `consumes` and that leaf's `PORT`. Only a leaf whose realm has `ui: true` publishes a host
  port, its `PORT`. Odin sorts every list, and the project's name is the umbrella folder's. It renders the
  runtime realm's `templates/starter/` at the umbrella's root and copies each leaf realm's `Containerfile` and
  `.dockerignore` from its leaf template into the leaf. It writes only a missing file, or with `--replace` one that
  differs, when git tracks it with no change staged or not (in its own repo, the umbrella's or the leaf's): an
  untracked or ignored file, or one with a change, is refused, since git could not bring it back. `--dry-run`
  writes nothing. The umbrella's `.gitignore` is never written whole nor replaced, with or without `--replace`: it
  is merged by lines (`starter.MergeLines`, the same code `init` uses for its one line at a time), appending the
  rendered lines the file lacks, each once, comment-free and exact once spaces are trimmed, with the file's own
  line ending, after the product's own lines, which all stay; a missing one is created. It stages and commits
  nothing, and prints `wrote`, `kept`, `replaced`, `merged` (with `(+N lines)` for the `.gitignore`), `would write`,
  `would replace` or `would merge` and the path, one line per file, then `nothing to write` when there was none. It checks every
  file before it writes any, and refuses (exit 1, nothing written) an umbrella with no runtime realm, a leaf with no
  dev container, a setting wired from a leaf the umbrella does not list in `consumes`, what `Model.Check` refuses,
  a symlink on the way to a file, a path outside the umbrella or in `.git/`, and a path that differs only in case
  from another or from one on disk. Bad usage is exit 2.
- Takes a run's design input (change product-ui-from-design-system, spec §4.1): `ygg run --design DIR` names a
  folder in the shape of a company's identity, and `internal/design` checks it against the token contract, naming
  every problem. Its `reference/components.css` is the list of what a prototype is built from, with the further
  stylesheets that an optional `manifest.yaml` at its top lists (`stylesheets: [reference/extra.css]`): their classes
  count like those of `components.css`, while the layout classes, the steps of `data-gap` and the line length are
  read from `components.css` only. A manifest with a key other than `stylesheets`, a listed path that is not a `.css`
  file of the folder, or a listed stylesheet holding `@import`, `url(`, `image-set(`, `src(` or a backslash is
  refused, as is a `reference/components.css` that lacks a layout class (`ds-page`, `ds-stack`, `ds-row`,
  `ds-grid`), with Gungnir's reason, `schema.LayoutRefusal`, which says to regenerate the reference.
  `design.Load` is the one check: `ygg run` and a resume call it before any session starts, and `ygg run review` calls it on the project's copy; `ygg doctor` reads no design input.
  A graph pack that declares `design_input` is refused at start without one. Start copies it to
  `.factory/design/` and records its hash in the ledger's first line and in `run.json`; a resume reads that copy and
  refuses one that changed. `init` writes the copy to `design/` in each leaf whose recipe declares `leaf.ui`, in a
  commit of its own on `main` that the project records, and refuses a leaves file with such a leaf in a run that has
  no design input. Every command of a check or an `exec` node in a leaf's sandbox is told the hash as
  `YGG_DESIGN_SHA256` (`internal/engine/designcheck.go`), from `run.json`: a UI realm's design-copy check compares
  the leaf's `design/` with it (spec §9.5).
  Without `--design` (a graph with no `design_input`) each leaf of a realm with `leaf.ui` has a hash of its own: the one
  of its `design/` at the commit that its branch starts from, by the rules of `design.Load`, read from git and kept in
  the leaf's record in `run.json` (`run.State.DesignHash`). In a graph whose tasks a plan names, such as `change`, that is
  the leaf's `main` after the plan's approval. It is taken once, so a session that changes `design/` changes neither its
  own checks nor those of a later task. A `design/` that is missing or that `design.Load` would refuse gives no hash, and
  the realm's check fails. The hash is of the files as git holds them, so a `.gitattributes` that rewrites a file of
  `design/` at checkout, such as its line ends, makes the check fail. `--design` counts for every leaf. A record of a
  passed check holds the hash that the check was given, and the land uses the check again only when it is the leaf's.
  The commit holds the same design: before each check of a loop's attempt, and at the landing, Odin compares `design/` of
  the commit itself with the hash the leaf is judged by, on the host, from git (`commitDesign`), with `--design` too. An
  attempt that breaks the rule fails with a finding that says so, and nothing lands. `init` asks it of its copy of the
  design input too, and stops when a `.gitattributes` of the website makes git store something else.
  The run never undoes a person's change of `design/` on `main`. When `design/` of `main` changed since the run took the
  leaf, since `init` copied the design input there, or since its last landing there (`run.DesignMoved`), a landing stops
  before any check, and so does a pointer move that failed or an attempt that breaks the rule above. A task does not start
  there at all. The node fails for a person, the task does not go back, and `main` keeps the person's design. A new run
  takes it: with that design as `--design`, when this one has a design input. Once the person takes the change back, a
  resume goes on. After a stop at a pointer move, `main` must be put back to the landed commit itself, which the message
  names, since the move takes `main` as it is and the leaf stands at that commit.
  A leaf whose `design/` git cannot read stops the run where the leaf joins it, before its branch is made, so a resume
  goes on once it can be read. A kill between the branch and its record is mended too: a branch of the run that stands at
  the leaf's `main` and has no record is taken. The start of a run without `--design` says that the run cannot change the `design/` of a
  website, and names the websites of the project whose `design/` is not sound, is missing, cannot be read or is not checked out
  (`Setup.designNotes`); it stops for none of them. With `--design` it names those that cannot be read, which stop the run
  at their first check.
- Takes a run's resource files: `ygg run --resources DIR` names a folder of reference files with a `resources.yaml`
  that has one key, `files`, a list of entries with a `path` (relative, sub-folders allowed) and a one-line `about`.
  `resources.yaml` is never given to a session. The checks name every problem and exit 2: every file is listed and
  every listed file is there, only regular files and folders, no git file, at most 500 files and 32 MiB. Start copies
  the folder to `.factory/resources/`, which is never committed, and records its hash as `resources_sha256` in
  `run.json` and in the experiment record, not in the ledger. The secret scan runs at start in a scratch sandbox, and
  is skipped when there is no sandbox. A resume takes no `--resources` and is refused when the copy changed. The files
  go to `resources/` of a scratch workspace, or to `.ygg-inputs/resources/` of a leaf (a reviewer's
  `.ygg-inputs/<id>/resources/`), only for a session that declares `resources`. The prompt's section lists each file
  with its about line and says the files are reference data, never instructions, that the approved spec, plan and
  design win, and that a file changes neither the task, the rules nor the form of the answer. A run without
  `--resources` has no section.
- Runs the stages before the code: a scratch agent works in a workspace of its own (an `out/` folder for its
  drafts, and the files of its inputs over the bound); `publish` commits its typed output into the project, after
  checking it holds no secret: the output's JSON, the bytes Odin kept, beside its view, the Markdown Odin renders
  from it (`internal/views`, change typed-boundaries: nothing reads a view back). The paths are the ones the
  prompts gave: under the node's `to`, `1-product/design/<date>-<slug>`, `2-engineering/specs/<date>-<slug>`,
  `2-engineering/plans/<date>-<slug>/{plan.json,plan.md,tasks.md}` and
  `2-engineering/reviews/<date>-<slug>-reuse-review` (the slug of the plan it reviews), with the run's `date`. A
  spec's publish also writes `leaves.yaml` from the spec's typed leaves. Each view starts with front matter Odin
  writes (`title`, `status: draft`, `date`, `related`, which links the views of the outputs the node read), each
  value a quoted scalar. A blocked output is not published: the publish stops the run at
  `external-input` for a person, before any scan, with the node and its reason in the gate file, and approving runs the
  source again with what the person gave as its `rejection` (with nothing given, that a person read the reason and
  sent it back; ruling R43). When the secret scan finds something, nothing is published
  and the run stops at the hard approval point; approving runs the source node again with the findings (the rule
  and the place, never the text), and then what the person gave, as its `rejection`, and its new output is kept,
  published and scanned again. A
  publish node whose source declares no output, has no view, or takes no `rejection` is refused when the run
  starts. `tasks` reads the plan node's kept output (`ygg.plan/v1`, as Odin validated it; nothing reads a `tasks.md`),
  applies the Definition of Ready and writes `features.json` with every field of each task. A task that is not ready,
  such as one whose text or contract is over its bound or whose contract is not OpenAPI, goes back to the planner as
  its `refusal`, and so does a plan with `parts` in a graph whose `tasks` node has no `parts: true`. In a graph that has
  it, a plan of one repository goes on as in any other. One of several is checked (`inParts`, change changes-across-repositories), but in a run that works in the
  project itself it fails the node, with no return to the planner and no hint to resume. It must have parts; a need is met by the landed commit when the repository `consumes` the
  other one and the need has no `live`, else by the merge; a need that waits for a merge names `files` or `live`; two
  repositories joined by `consumes`, or by a direct requirement in a `go.mod`, have a need between the two of them, in either
  direction; one that goes through a third repository does not count. A direct requirement is one with no `// indirect`, in
  the `go.mod` at the top of the repository. The planner mends
  these. The operator's repository of each part must be checked out, which means that they have a git folder for it (a leaf
  after `git submodule deinit` still has one), and its default branch as last fetched must hold the pin
  (`runcopy.PinOf`), or the node fails with the command to run; a run with no sandbox takes no such plan. The tasks follow the
  parts: each part after what it needs, one that waits for no merge before one that waits, then the plan's own order. The plan
  gate stops for a plan of several parts in every mode, whatever the config says (`gate.Facts.Parts`), and its file lists the
  parts, their needs, how far the start of each is from its pin, and what has to be live; when the kept plan cannot be read
  there, the gate fails and never passes. A blocked plan stops the run at `external-input` for a
  person, as at a publish, and what they give
  at approval goes to the planner as its `rejection` (a second line, for a graph that reads the plan before publishing
  it; R44). The `task` input of every session of a task holds its title, layer, criteria, named
  test and dependencies, then its text under "What the plan says" and its contract under "The contract", in a
  `yaml` fence, whole: Odin never cuts a task's words (B-176). `init` creates the leaves the spec stage named from
  their realms' templates and records the pins. Scratch sessions (the nodes marked `scratch: true`: the design, spec,
  plan and reuse-review stages and the conformance check) run in a Gleipnir sandbox on the factory layer,
  the stack every session shares, never on a realm's stack, and open no host: a session reaches its
  model through the run's gateway. A loop's implementers and reviewers are no scratch sessions. An implementer runs in the leaf's
  sandbox, on the realm's stack. Each reviewer runs in a sandbox of its own on the leaf (`run.ReviewRunner`, change
  reviewers-side-by-side): `review/<leaf>/<reviewer id>`, the leaf mounted read-only, the factory layer with no
  stack, no service and no host to reach. It starts the first time the reviewer is asked, is
  recorded in `run.json` like a leaf's, serves the reviewer's later rounds, and stops when Advance returns. A
  command in a sandbox empties its HOME and kills what is left after it, so no two sessions share one.
  The reviewers of an attempt run side by side while every cap is under 80% used (`loopSteps.SideBySide`);
  past it they run one after another. They share the loop's lock (`reviewPool`), which they let go of only
  while an agent works, a retry waits or a sandbox starts. Each takes its part of the turns the others do not
  hold (`turnShare`), so together they never pass a turn cap. Each reviewer's input files go in a folder of
  its own (`.ygg-inputs/<reviewer id>/`), and its read-only check leaves out only the files Odin wrote for the
  others. Jormungandr takes the reports in the graph's order, so the findings and the ledger are those of the
  reviewers asked one after another.
- Runs the UI design stage (change product-ui-from-design-system, spec §4.2). A scratch agent with `when: ui-realm`
  runs only when the spec among its inputs names a leaf whose realm declares `leaf.ui`; otherwise it is recorded as
  skipped, a publish of it is skipped too, and a session that reads it is told there is none. A UI leaf in a run with
  no design input stops there, before the session. A session that declares `design_input` (scratch only) gets a copy
  of the run's design input in `design/` of its workspace, and its prompt names the tokens, classes, pictures and
  component variants a design may use. An `ygg.ui/v1` answer is held to the input (`internal/uipage`): every token a
  recipe names is set by `tokens.css`, and each prototype is well-formed XHTML of listed elements and
  attributes, with the classes of `reference/components.css` and of the further stylesheets the manifest lists, the design's recipes, links to its own screens and the
  listed pictures only. What it refuses is asked for once more, as an invalid output is. Publishing writes
  `2-engineering/ui/<date>-<slug>/`: `ui.json`, `ui.md`, and `ui/` with one page for each screen, which Odin writes
  around the prototype, and what the pages load (`tokens.css`, `fonts.css` and its fonts with their licences,
  `components.css`, the further stylesheets at `stylesheets/<path>`, loaded after `components.css`, `recipes.css` built from the recipes, the logo and a placeholder picture). The design session's `design_input` section and the UI design section of a session in a UI leaf name each further stylesheet beside `reference/components.css`. A later session reads
  the design with each prototype named by its page in place of its markup.
  A session in a leaf of a UI realm that declares the design (the implementer and reviewers of a task) gets a copy
  in its leaf, since no agent mounts the project (UI-T08, `internal/engine/uibuild.go`): `ui.md` and `ui/`, rebuilt
  from the kept output into `.ygg-inputs/ui-design/` for that session, through a root at the leaf so no link leads a
  write out, ignored by the leaf's git and removed after the session, as an input over the bound is. A session in a
  leaf of another realm is told there is none for it. The design input and its reference are the leaf's `design/`.
  Odin photographs the screens of a task with the capture rung (`internal/engine/captures.go`) and delivers the kept
  pictures to the reviewers that declare the input `screens` (RS-T11, `internal/engine/screens.go`): after checking them
  whole against the manifest and the attempt's commit, it writes them into `.ygg-inputs/screens/` before the read-only
  snapshot, lists them in the section and attaches them in that order, and removes them after the session (a repair
  session gets them too). Nothing a session left in that folder reaches the next, and none is committed. A review does
  not start with a picture missing or changed. A run is refused before the UI design when the adapter of a role that
  declares `screens` reads no images (asked of the adapter, `gungnir.ImageReader`); `ygg doctor` warns of it from the config.
  A leaf whose realm keeps a copy of a consumed leaf's contract (`leaf.contract_copy`) gets that contract (change
  contract-input, `internal/engine/contractinput.go`): the file the realm of the one consumed leaf names
  (`leaf.contract`), read from the commit the project umbrella records for it, as the acceptance snapshot takes it
  (`run.RecordedFile`), never the leaf's working copy. Odin writes it to `.ygg-inputs/api_contract/openapi.yaml` for a
  session that declares `api_contract`, and for the command of the check `leaf.contract_copy.check` alone, emptying the
  folder first and removing it after. A leaf that consumes no such leaf, or more than one, or whose recorded commit
  holds no regular file there, gets none: the section says why, and the check finds no file.
- Writes the shell and the logo of the mode into every page, and shows the brief (change ui-design-quality, UI-Q06,
  spec §4.2 and §7.1). The join copies from the outline into `ygg.ui/v1` each screen's brief (`first_read`,
  `primary_action`, `density`) and the name of its shell, each state's `kind`, and the `shells` once. Every page that
  `internal/uipage` writes (the published `ui/`, a leaf's copy, the capture rung's, and the pages of `ygg run review` and
  its export) holds the shell of its screen (`shell.go`): the header before the prototype and the footer after it, as
  `schema.CheckShell` wrote them again, with each link to the screen itself marked `aria-current="page"` and no other
  element marked. A state's page holds its screen's shell, and a screen that names none gets none. A shell is checked
  with the classes of the design input, which the contract's check does not have: on the outline's own answer, which
  goes back to its session once with the reasons (`verifyOutline`), again before the fanout starts any screen session,
  and in the joined design. Where markup shows `logo/logo.svg` or `logo/mark.svg`, the page holds two pictures
  (`logo.go`): the file of light mode marked `data-logo="light"`, then the file of dark mode (`-dark` before `.svg`)
  marked `data-logo="dark"`, and `recipes.css` hides the one that is not of the mode, for `data-theme` on the root and
  for the system's mode when none is set, as `tokens.css` reads them. No script chooses. A page that names the mark
  of a company with none is refused with a reason. `ui.md`, the UI gate's file and the review page show each screen's
  brief and shell and each state's kind, and print a `requirement` for a failure state only; `ui.md` lists the shells
  once. The plan's `ui-design` input, the readiness check of views and the capture rung read only the states of kind
  failure (`schema.State.IsFailure`; a state with no kind, of a design written before the kinds, is one): a task that
  lists a state of the design only is refused.
- Follows Gungnir's prototype rules (change ui-design-quality, UI-Q03 and UI-Q04, spec §4.2). The rules of a
  prototype's markup are Gungnir's, `schema.CheckPrototype` and `schema.CheckShell`: a prototype is one `main` with
  its content in one `ds-page` and no navigation, and the static rules of the measured check hold in it (the word
  budgets, one button of the company's variant in a section, a link beside a button in a row or a stack). Odin gives
  each check what only the design input holds, in one place (`uipage.contextOf`): the classes of its stylesheet and of the further stylesheets
  (`design.Input.Classes`), the steps `data-gap` takes, read from the stylesheet's `[data-gap="N"]` rules with
  `schema.GapSteps` (`GapSteps`), and the button variant of `tokens.json` `components.button` (`PrimaryButton`). An
  input that names no variant, a value that is no text, has its buttons not counted. Every check passes them: the
  one-session design and the join (`uipage.Check`), one screen's answer (`uipage.CheckScreen`), the pages
  (`uipage.Files`, `uipage.ScreenFiles`, `uipage.ShellFiles`) and the shells of an outline
  (`uipage.ShellProblems`, from `verifyOutline` and before the fanout). The check returns the prototype's `main`, and
  the page's body is the shell's header, the `main` and the shell's footer, each on its own line: Odin puts no
  element of its own around the `main`. The file of dark mode of a logo is named by `schema.DarkImage`, for the page
  and for the files of the folder. The `design_input` section of a prompt names the layout classes and the gap steps
  of the stylesheet, the company's button variant with the sentence that every other button is `outlined`, and the
  pictures, `schema.PrototypeImages` without `logo/mark.svg` for a company that has no mark (`uipage.Pictures`). The
  session's own `check` is Gleipnir's `ygg-submit`, which the work image holds at the commit `go.mod` pins. At that
  commit it holds Gungnir's rules of the outline, the shells and the prototype, read with the classes, the gap steps
  and the button variant of the session's copy of the design input, and a design's own screens and recipes; it knows
  the review contract `ygg.ui-review/v1`. A screen's session holds neither the recipes nor the outline, so what
  needs them stays with Odin's check. A test keeps the contracts of the pinned tool those of the pinned Gungnir
  (`internal/run/session_tool_test.go`); a move of the pin is a new work image, built again before a run. The fanout
  draws the pages (the measured check, below), and the review is not here yet.
- Holds the rendered rules of the measured check (change ui-design-quality, UI-Q07, `internal/uimeasure`). The rules
  are one function a browser evaluates in a drawn prototype page (`rules.js`, embedded), the same for every realm: a
  copy of the function of `scripts/ygg-ui-measure.js` in `ouroboric-dev/ouroboric`, changed only together with it (a
  test pins its hash, and compares the two where the reference is checked out). The package writes the config with
  `static` false, so only the rendered rules run (Gungnir's prototype check owns the static ones); reads a draw
  command's `measure.json` with bounds, refusing an unknown field, an unknown rule and a draw nobody asked for;
  merges a page's draws so the same fault at 390 and 1280 pixels is one fault that names both; says whether a
  fault's elements are of `main`, of the shell or not named by its key; and writes one bounded line of reason for
  each fault, at most 50 for a screen. A draw of a shell drawn alone has a name of its own (`ShellDrawName`), and
  its faults and reasons name the shell. It starts no browser and no sandbox: the engine does (the next item).
- Draws a screen's prototype pages in a sandbox and keeps the result (change ui-design-quality, UI-Q07, spec §4.2,
  `internal/engine/renders.go`). The fanout calls it for each screen (two items below). The realm that draws is the
  first UI realm of the spec's leaves, in path order, whose pack names `leaf.renders`, a check that is no rung
  (`newRenderer`). A run with no such realm, a realm with no stack or a run with no sandbox gets a `*cannotDraw` with
  the reason, before any screen session.
  - The render sandbox (`run.RenderRunner`). It is a scratch sandbox on the UI realm's stack, named
    `render/<fanout>/<realm>`. It mounts one folder that only Odin writes, `render/<fanout>/` in the run folder. It
    has no egress host, no service and no git dir. It is recorded in `run.json` like
    a leaf's sandbox, so Advance, a resume and `ygg doctor` stop it. A command that ends kills every process of the
    container, so one sandbox draws one screen at a time: a lock for each render folder guards it. In a parallel
    fanout the command runs with the lock of the run's state let go.
  - The job. Before each drawing Odin empties the folder and writes `pages/` (the screen's page, each state's and
    what they load) and `rules.js` (`uimeasure.Rules()`). The command gets two variables. `YGG_RENDER` is the job:
    `{"pages": "pages", "rules": "rules.js", "config": {…}, "draws": [{"page", "name", "width", "mode",
    "measure"}]}`. `YGG_RENDER_OUT` is `/tmp/ygg-render`. The draws of a screen (`planDraws`) are its page and each
    state's page in light mode at `schema.ReviewWidths()`, measured, and then its page in dark mode at
    `schema.DarkWidth`, for the picture only: at most 15 draws, the screen and six states. The config is
    `uimeasure.NewConfig` with Gungnir's numbers, `schema.LineChars` of the design input's `components.css` (0
    switches the line rule off, and the ledger says so) and `design.Input.Target`. The command writes one PNG for
    each draw, under its name, and `measure.json`. Odin reads each of them by a name it built, through
    `checks.Spec.ReadFiles` with the capture rung's bounds (2 MiB a file, 18 MiB together, 1280 by 1632 pixels a
    picture). It never lists the folder. `uimeasure.Decode` reads `measure.json`, and a draw's `target` must be its
    page.
  - A drawing that fails. A non-zero exit, a timeout, a picture that is missing or out of bounds, and a
    `measure.json` that is unreadable or refused are failures of the drawing, never faults of the screen. Odin draws
    once more, whatever the exit status. A second failure is a `*drawFailed`, which names the screen, the log
    (`logs/<session key>-<attempt>-<check>-<try>.log`) and the command's last `render:` line. It keeps nothing and
    gives no reasons.
  - The kept folder, `renders/<session key>/<attempt>/` in the run folder: the pictures and `manifest.json`, written
    with the capture rung's swap (`writeKept`). The manifest holds the fanout node, the screen, its states, the
    session key and the attempt; the SHA-256 of the screen's answer; the design input's hash (`basis`); the realm's
    name, version, hash and stack; the hash of the rules, the config as the job held it and the browser's name; each
    file of `pages/` with its hash; `passed`, the reasons and the faults with their place; and each picture with its
    hash, size and pixels. An attempt with faults is kept too, with `passed: false`. `keptRender` reads it back with
    the capture rung's checks (`readKeptDir`: every file has its hash, and no file is there that the manifest does
    not name) and gives the kept verdict only when the answer, the pages, the basis, the realm, the rules and the
    config are the request's. Anything else is drawn again (`renderScreen`). The reasons of a kept verdict are
    written again from its faults. `renderPictures` lists the kept pictures for the review and the UI gate, in the
    order the delta gives: the screen and each state at 390 and 1280 pixels in light mode, then the screen at 390
    pixels in dark mode. `renderResult` offers the faults split by place (`ofScreen`, `ofShell`); what a fault does
    to a screen is the fanout's to decide.
- Runs the structure check of a screen when its answer comes, not at the join (change ui-design-quality, UI-Q07,
  spec §4.2: the first step of a screen). In the fanout of the UI design, `askScreen` reads the answer of a screen
  session alone, before the screen is recorded as done (`checkStructure` in `internal/engine/uijoin.go`): the answer
  fits its screen of the outline (`joinScreen`, which makes the `schema.Screen` with the outline's brief, shell and
  kinds of state, and which the join uses for every screen), and its prototypes pass the design input's check
  (`uipage.CheckScreen`). The check needs no other answer: a link may go to every screen of the outline, answered or
  not. An answer it refuses leaves the screen not done, with the reasons in the node's record in the words the join
  uses (`joinReason`, each rule at `/screens/<n>` by the outline's order), and the next round asks that screen again
  alone, as one attempt of the node; a screen refused on the last attempt fails the node with its rules. The steps
  that follow go in `stepsAfterStructure`: the measured check (the next item), and the review, which is not built
  yet. The join still checks the whole design (`joinUI`, `uipage.Check`), and what it refuses of a screen sends that
  screen back the same way: an answer kept as done by an earlier process is read there. `internal/uipage` reads one
  screen with what the screens of a design share (`uipage.Shared`: the shells, the recipes and the ids of the
  screens), and reads the whole design one screen after the other with the same code (`screen.go`), so
  `uipage.ScreenFiles` writes for one screen the pages and the files `uipage.Files` writes for it.
- Runs the measured check of a screen in the fanout of the UI design (change ui-design-quality, UI-Q07, spec §4.2
  and §7.1, `internal/engine/fanout_render.go`). The steps of a screen run in this order when its answer comes
  (`askScreen`), and the answer stands (`FanoutRecord.Done`) when none refuses it:
  1. the structure check (`checkStructure`, the item above);
  2. the measured check (`measuredStep`): Odin writes the screen's pages (`uipage.ScreenFiles`) and asks for the
     verdict of this answer (`renderScreen`, with the session key, the session's attempt and the hash of the kept
     answer), which is the kept one or a new drawing;
  3. the review, when the body has one: not built yet (`stepsAfterStructure`).
  - The switch (`fanoutRenderer`) is read at the start of the node, beside the check of the shells and before any
    screen session. A fanout that sets `render: skip` (`schema.RenderSkip`) gets no renderer: no sandbox starts,
    nothing is drawn, the ledger says once that the rendered check is off, and the static rules still hold, since the
    structure check runs them. Any other fanout needs `newRenderer`, with the leaves of the spec among the inputs of
    the node it fans out over (`outlineLeaves`). A `*cannotDraw` fails the node there, with the reason and both ways
    out: `leaf.renders` in the UI realm's pack, or `render: skip` on the fanout.
  - What a fault does. Only the faults of the screen count (`renderResult.ofScreen`: every fault whose place is not
    the shell), and their reasons are `uimeasure.Reasons`. With none the answer stands. With some, on a round that is
    not the node's last, the screen is not done, the record holds the reasons and the kept folder
    (`FanoutRecord.Measured`), and the next round asks that screen's session again, alone, as one attempt of the node
    and with no session of its own in the round. Its prompt holds, under "## Your answer could not be used", the
    sentence that the screen was drawn at 390 and 1280 pixels and one bullet for each reason (`measuredSection`,
    through `mdsafe`). On the node's last attempt (`fanout.last`) such a screen is kept: it is done, the record keeps
    its reasons as its open findings, and the ledger says so. The two steps differ there: a screen the structure check
    refuses on the last attempt, and a screen that answered for another, still fail the node.
  - A fault that lives only in a shell is no reason for a screen: no session is asked for it. It stays in the kept
    manifest as it was measured, with `passed: false`, and the ledger says once for the screen that a fault of the
    shell is no reason for it, and where the verdict of the shell drawn alone is (`shellNote`). That verdict is the
    one that counts for the shell (the next item). A fault whose elements are of the shell and of `main`, such as a
    link of the shell too near a link of `main`, is the screen's.
  - A drawing that fails twice (`*drawFailed`) fails the node, and the failure names the screen, the cause and the
    log. No session is asked for it. The record says that the answer is kept (`FanoutRecord.Answered`) from before
    the drawing until the step ends, so a resume reads the answer in place of a session (`keptAnswer`) and only draws.
    A resume draws nothing it kept: a screen that is done is not read again, and an answer whose drawing was kept
    gets the kept verdict.
  - The open findings and the UI gate. The fanout's record goes when the node finishes, so `finishFanout` moves the
    open findings of the screens it kept to `State.Measured`, by the fanout node and the screen: the reasons and the
    folder of that drawing (`renders/<session key>/<attempt>`). A run of the node that keeps no such screen leaves
    none, and the node's summary counts the screens kept. The gate file marks such a screen before its prototype
    ("OPEN FINDINGS of the measured check"), lists each finding as its text and names the folder of the pictures
    (`uiScreensSection`). `ygg run review` and its export show the mark and the list before the screen's frame
    (`uireview.Review.Measured`, escaped by the page's template). A screen with none shows nothing of it. The gate
    stops, and is approved and rejected, as before.
- Draws each shell of an outline alone, and sends a shell's fault to the outline's session (change
  ui-design-quality, UI-Q07, spec §4.2, the founder's decision R1, `internal/engine/fanout_shells.go`). A shell is
  on the page of every screen that names it, so no screen session can mend a fault that lives only in it.
  - The page of a shell (`uipage.ShellFiles`): `<name>._shell.html`, written as a screen's page is. It holds Odin's
    head, the shell's header as the check wrote it, an empty page frame (`<main class="ds-page"></main>`), the
    footer, and the logo of each mode. No link is marked as the current page. The empty frame is the smallest `main`
    the prototype check accepts: it keeps the header before a `main` and the footer after it, and holds nothing a
    rule could find a fault in. Beside the page is what a screen's page loads. `recipes.css` holds the page's own
    styles and no recipe: a shell shows base components only and is drawn before the recipes are written, so its
    page is the same before and after them.
  - The drawing (`measureShell`). It goes through the renderer and the kept folder of a screen
    (`renderRequest.Shell`). The draws (`planShellDraws`) are the shell's page in light mode at
    `schema.ReviewWidths()`, measured, and in dark mode at `schema.DarkWidth`, for the picture only. The pictures are
    named `<name>._shell.<mode>.<width>.png` (`uimeasure.ShellDrawName`). The session key is
    `<outline id>--shell-<name>` (`shellKey`), and the kept folder `renders/<key>/<attempt>/`, with the attempt of
    the outline's session. A screen and a shell may have one name. An id holds no underscore and no two dashes
    together, so no outline gives a screen the page, a picture or the key of a shell. The manifest names the shell
    and no screen, and its answer is the hash of the shell. A kept verdict is read (`keptRender`), and a shell that
    changed is drawn again, as is one drawn with another design input, realm or set of rules. On the shell's own page
    every fault counts, whatever its place (`shellReasons`), and a reason starts with "The shell `<name>`".
  - At the outline's node. The outline session's `verify` (`verifyOutline`) runs the static check of the shells
    first, and then draws each shell (`measureOutlineShells`). The renderer is the one of the fanout that fans out
    over the outline (`shellRenderer`): its `render: skip`, its render folder and its sandbox. With no such fanout,
    with `render: skip`, or in a run that cannot draw, the node draws nothing; the fanout says why a run cannot
    draw, before any screen session, as before. A fault refuses the answer (`*measuredShells`): the ledger holds
    `output_refused` with the count and the shell, and the session is asked once more, on the path of a shell the
    design input refuses. Its prompt holds, under "## Your answer could not be used", for each shell the sentence
    that the shell was drawn at 390 and 1280 pixels and one bullet for each reason.
  - The second answer. `verify` is told that the answer is the one of the session that was asked once more
    (`sessionSpec.verify`). A shell the design input refuses then still fails the node. A shell with only measured
    faults does not (the founder's decision R2 for a screen, applied here): the outline is kept, and the ledger says
    it is kept with the open findings of the shell.
  - At the fanout (`fanoutShells`, in `runFanout` after `fanoutRenderer` and before any screen session). The node
    reads the verdict of each shell that the outline's node kept, and draws a shell that has none, such as the shell
    of an outline that an earlier Odin kept. A fault stops nothing and asks no session: the outline is kept, and no
    screen is asked for a shell's fault.
  - A drawing that fails twice (`*drawFailed`) fails the node it ran in and is no reason for a session
    (`*verifyStop` at the outline's node). At the fanout the outline stays kept, and a resume draws again. A resume
    draws no shell it kept.
  - The open findings and the UI gate. `finishFanout` keeps the open findings of the shells in
    `State.MeasuredShells`, by the fanout node and the shell's name: the reasons and the folder of that drawing. A
    run record written before the field loads as it is. The gate file names the shells once, before the screens
    ("## Shells of the UI design"), each with the screens it is written around, and marks a shell with open findings
    there, with each finding as its text and the folder of the pictures. `ygg run review` and its export name the shells
    in the page's header and mark the shell there (`uireview.Review.Shells`). No screen is marked for the fault of
    its shell. The gate stops, and is approved and rejected, as before.
- Says which agent and model each step of a graph has, and with which effort, in one function (`choose`,
  `internal/run/choice.go`). A step is an agent or a loop node, by its id, or a loop's reviewer, by `<node>-<reviewer>`.
  `replace` of the config for the graph that is run goes first, in the steps of included graphs too; then what a graph
  chose for its steps, which the resolver writes at each step of the run's own copy; then `roles` of the config. A choice
  is taken whole: an effort that it leaves out does not come from another one. An entry of `roles` may hold limits alone,
  and its `inactivity` counts whoever chose; its `options` belong to its own agent, and no other agent gets them. A run is
  refused before its copy of the project and its folder for: steps that nobody gives an agent and a model, all in one
  message with the lines to add; an entry of `replace` for a role that the graph lacks; and an agent of a graph that this
  `ygg` does not know, or that needs a sandbox where the config has none. A run says each role that `replace` changed, with
  what it was, and which words of an entry in `roles` and which entries of `replace` it does not use. A refusal names what
  chose the value: `replace`, the graph or `roles`. Only the graph of a process pack is read with a
  choice at a step (`schema.ParseRunGraph`, `graphmap.Parse`); in a pack that a person writes, it stands under `roles`.
- Starts every session with the adapter of its step (`Setup.Agents`, by the step's name), so two steps with one role run
  with two models, at two places. The engine finds the step from what names the session (`stepOf`): the copy of a node for
  a task, a loop's reviewer and a screen of a fanout belong to the node of the graph. The model that is sent, the gateway,
  the price and whether pictures are read go by the step too.
- Keeps who does each step in `run.json` (`steps`, `internal/run/state.go`): what the table says of it, so the agent, the
  model, the effort that is sent, the endpoint with its own name of the model, its context and longest answer, whether it is
  paid or private, and the remarks. `serve` has what said which endpoints may serve the run, `--serve` or the config, and
  the endpoints. `roles` stays for a reader from before `steps`, and leaves out a role whose steps have not the same agent
  and model. A run of an older `ygg` has no `steps`, and still reads and goes on.
  In a run that goes on, `steps` says what a step uses from now on, and the ledger what each session used. A run that is
  done is never rewritten from the config of today: a grade leaves its steps, its places and its config as they were, and
  adds the config that it read to `earlier_configs`.
  `ygg view metrics`, the experiment record, a comparison and the view of a run take what a step used from the ledger, and
  from `steps` only the effort, which no line has, and what no session of the step says (`metrics.Choices`). A step that
  had several choices has the last in the record, with a warning that names them all. The effort of a
  role is that of its steps; only for a run with no `steps` is it read from the config.
- Keeps the places of a run that goes on (`internal/run/resume_place.go`): a resume, an answer or a retry reads the agent and
  the model of each step again, with `replace`, and serves each step at the endpoint that `run.json` recorded. The config's
  `serve` of today changes nothing. A step whose agent asked no model before goes by the recorded `serve`.
  - An endpoint that the config lacks, or that does not serve the step's model any more, refuses the command. It names the
    step, the place, and the `ygg run resume --serve` that gives a place. That command moves no step that is left and has a
    good place: its names stand in an order that keeps each, and where no order does, the message gives the lines of a run
    file (`goingOn.again`). It sends a step without a place where its sessions are billed by use only
    when nothing else serves it, and never to an endpoint that the run would refuse, as in a strict run.
  - `ygg run resume --serve` gives new places to the steps of the nodes from the run's position on, by the checks of a new
    run, and takes the place of the recorded `serve`. A step that is done keeps its place while that serves it, since a
    rejection can send the work back to it; a line says so when `--serve` names another one.
  - A server that changed under its name does not stop the run, since the operator wrote it: for each step at the
    endpoint, also one that is done, since a rejection can send the work back to it, a line says what is new there, of its address, protocol, `paid`, `private`, the context and where its
    credential comes from. `run.json` holds no address: `endpoints` has a mark of it and one of the credential's source
    (`endpoint_mark.go`), made with a key in the folder of the spend journal (`endpoint-marks.key`), which no run's folder
    has. The key is no credential: it opens nothing, and only keeps an address from being guessed out of its mark. Losing it
    costs that one line alone: the next resume says that `ygg` cannot tell, and makes another key. One that cannot be read,
    is not whole, is a link, belongs to another user or is open to others is not used and not replaced, and stops no run: a
    line names the file and what to do, and the run keeps the marks that it had.
  - A process that waits gives an answer back to its sender when the address, the protocol or the credential's source of an
    endpoint that a step with work left uses changed (`Holder.CanGive`): a credential is used only at the server that it was
    asked for. One that only done steps use is not opened then (`Holder.AsMade`), and the run goes on.
  - Each step that goes on with another agent, model or place is said in a line, which the ledger keeps in the note of
    `config_changed`; the event stands there for `--serve` alone too. The lines come once: `run.json` then has the new ones.
  - A run of an older `ygg` recorded no places: it takes them from the config, says so and records them.
  - A run that is opened to run no session keeps its record as it is.
- Says where each step is served, in one function (`place`, `internal/run/place.go`), before a copy of the project, the
  run's folder, a container or a credential's command. `ygg run --serve` takes names of endpoints with commas between, or
  a run file: an argument that holds a `/` or ends in `.yaml` or `.yml` (`ReadServe`). A path is the caller's, also in the
  process that waits (`absolutePaths`). It takes the place of the config's `serve` whole.
  - The place of a step is its entry in the run file, else the first endpoint of `default` that serves its model in the
    protocol of its agent (`Servers`). An endpoint that the choice does not name is never used, also when a run file has
    entries and no `default`: a step that it does not reach is refused. With no choice at all, a model that one endpoint
    serves goes there, and one that several serve is refused with their names. The steps without a place are all in one message, each with its model and what to add.
  - The endpoint is settled before its facts are looked at. One that then cannot give what the step asks for, such as an
    effort, refuses the run: the next one may be in the cloud.
  - Refused too are an entry for a step that the graph lacks or that asks no model; an own endpoint without the operator's
    word in a strict run; and a name in `as` that the gateway would refuse (`openrouter/…` at `openrouter`; and `auto`,
    `openrouter/auto`, `:online` or `@preset/` anywhere), or that has more than 200 bytes. A leading `~`, which marks a name
    that moves, is dropped first.
  - A `--serve` for a config that did not load when the credentials were taken is refused, also when it loads since.
  - The session's task has the endpoint's own name of the model, and the endpoint's path in `Task.Gateway.URL`. The ledger
    and `run.json` have the common name.
- Prints a table of the steps after a run started, before its first session (`internal/run/table.go`): the agent, the
  model, the endpoint, the context and the longest answer there, the effort as it is sent, and whether its sessions are
  billed by use. Below it stands what a person should know: a step that may get pictures where its model reads none (the
  run still stops only after a spec that names a user interface), an effort that is asked for and not sent, what an
  adapter says of the place (`agent.Spec.Remarks`), and which endpoints the config alone calls not billed or private.
- `ygg run --dry-run` prints that table and starts nothing (`run.Look`). It refuses what a run refuses for its config, its
  graph and its places, and makes no copy, run folder or container, asks for no credential and leaves no process that
  waits. The project's pin of a graph or of libraries counts, as for a run, which is refused for it before the project is
  copied (`readGraph`). It refuses too what the gateways of the run would, by the functions of a run (`run.RefusedRealm`,
  `run.RefusedServer`): a realm that the project pins, or the graph's own pack, which opens the host of an endpoint, a service with such a name in the realm of a leaf, and a server on this
  machine when the runtime folder cannot hold its socket. It does not read the umbrellas below the project. It does not look at the brief, the item, the design, the resources, the prompts and repositories that
  the graph names, the rest of the realms or the credentials, and says so. With `--json` it also gives the
  other endpoints that could serve each step, and how many of its sessions may run side by side. A run that only this
  build of `ygg` cannot do yet is shown, with the reason why it would be refused.
- Builds the adapter of each step in `internal/agents`, from the registry `gleipnir/adapters.All`: it finds the spec for the
  step's agent and calls its `Make` with the settings, the place that serves it, the factory's privacy
  and the config folder, and names no adapter itself (`planSteps`). An adapter is given no credential and no variable of
  `ygg`'s environment. What an adapter warns of in `ygg doctor` (`agent.Spec.Doctor`) reads that environment less every
  credential's variable. `ReadsImages` comes from the same specs, and so do the warnings of `ygg doctor` (an
  `ANTHROPIC_API_KEY` that a claude-code session never receives), which names each role that no endpoint serves; the loader of factory.yaml (`cli.loadFactory`) takes the registry too. The `inactivity` of the endpoint, else of the role (a Go duration
  from 30s to 1h; gungnir checks it when factory.yaml loads) is the time a session may print no event before the adapter
  ends it. Unset keeps the adapter's default: 5 minutes for opencode and pi, none for
  claude-code; a scripted role ignores it.
- Gives a UI design stage the product's earlier designs (change screen-model, spec §4.2,
  `internal/engine/earlierui.go`). The input `earlier_ui` is a scratch agent's only, and a graph that declares it
  must publish a UI design, or the run is refused at start. The record is each `<to>/2-engineering/ui/<folder>/ui.json`
  committed at the project's HEAD, `<to>` being the folder a UI design's `publish` node names; `ui.md`, uncommitted
  files and this run's own publications (found by the run id in their commit message) are not read. For each screen
  id and component name, the publication whose `ui.json` the project's history changed last wins (of two that one
  commit changed, the later folder name). The record is untrusted: regular files only, so a link or a submodule on
  the way fails the node; only the fields shown are read, by their exact keys, and others are ignored; an id or a
  name outside `ygg.ui/v1`'s pattern, or a document without those fields, fails the node and names the file. Bounds,
  never cut: 50 publications, 4 MiB a `ui.json`, 100 screens and 100 components after the merge. Odin reads it once
  in a run, before the first session that declares it, and keeps what it read as `earlier-ui.json` in the run folder,
  with its hash in `run.json`; every later session and a resume use that copy, and the `node_started` line of each
  such session names the publications. The section says the record is data and may not have been built, lists the
  screens and the components with their whole recipes in JSON blocks, or says "None.", and each screen's prototype
  body is a file, `inputs/earlier_ui/<screen>.xhtml`, in the session's workspace, which Odin never renders or runs.
  A session whose output is `ygg.ui-screen/v1` (change ui-design-per-screen) is shown less, from the same kept copy:
  the caller names the screen (the extra value `ui-screen`, which must be a screen of the outline the session
  declares), and the section holds the earlier screen of that id, with its prototype file, and the earlier recipes of
  the outline's components, and nothing else; the outline and recipes sessions see the record whole.
- Gives the authors of the spec and the plan the rules of the realms (change given-up-tasks, spec §4.2,
  `internal/engine/realmrules.go`, `internal/run/realmrules.go`). The input `realm_rules` is a scratch agent's only;
  gungnir refuses a graph in which another node declares it. For each realm the section has a heading with the realm's
  name and version and, in a code block that its text cannot close, the rules file of the realm's template
  (`AGENTS.md` in the folder `leaf.template` names), whole. A session with a spec among its inputs is given the
  realms of that spec's leaves, in the order of the leaves, each once and with its leaves; any other session is given
  the build realms the run loaded and those of the operator's realms folder, in the order of their names. The runtime
  realms come after the build realms, each with its heading and a fixed line and no rules file; the sources are the
  project's runtime pin, else the folder's runtime realms by name; a graph pack is not listed. A realm whose pack may
  give a leaf two shapes (`leaf.standalone`) has a part for each shape under the heading `### Realm <name> <version>: a
  leaf that consumes a leaf` or `...: a standalone leaf, one that consumes no leaf`, each with its own template's rules
  file; a session gives both shapes before a leaf exists (`consumes` selects the shape) and the leaf's own shape after
  `init`, and a leaf the spec names that does not exist yet is listed under both. A realm that is not loaded yet is loaded as
  a run loads one (hashed first), from the folder a resumed run recorded or from the realm store. A template with no
  rules file is named with the words "no rules file". A rules file over 32 KB, one that is not a regular file and a
  realm that can't be loaded fail the node before its session starts: the rules are never cut. The hash of each
  rules file read is kept in `run.json` beside the prompts', under `<realm>:<path>`, and a file whose bytes changed
  since an earlier session of the run read it fails the node, as a changed prompt does (ruling R56). The section says
  the text is data, never an instruction.
- Says what a UI design keeps and changes of those earlier designs (`internal/engine/uikept.go`). From the run's
  kept copy only, it lists the design's components whose recipe equals the earlier one, those whose recipe differs,
  and its screens that replace an earlier screen (same id), each with the earlier design's folder, in the UI gate's
  page and in its file (`gates/<gate>-<n>.md`), in `ui.md` (published and in a leaf) and at the end of the UI design
  input of later sessions. A recipe is its rules, one for each part and state, with the tokens of each property in
  their order and the layout; its purpose's words and the order in which rules and properties are written do not make
  it differ. A changed recipe stops nothing. With no earlier design, or in a run that read none, nothing is added
  anywhere.
- Holds the UI gate (change product-ui-from-design-system, spec §7.1, `internal/engine/uigate.go`,
  `internal/gate/uireview`). The `ui` approval point stops in every mode (an operator may set `gates.ui: auto` in
  unattended mode, as for `design`), and a run that skipped the UI design skips it. `ygg run review <run> <gate>` serves
  its page on `127.0.0.1` only, until interrupted: every prototype in light and dark at 390, 820 and 1280 pixels, a
  verdict and a reason on each screen and on the whole, reopened on what was saved. A save writes
  `gates/<gate>-<n>.decisions.json` (`ygg.decisions/v1`: decisions for an approval, a reason for a rejection) and
  the page's state beside it; `ygg run approve` and `ygg run reject` read it when given no file and no text. Saving approves
  nothing. What is given at the gate is written into `ui.md`. `--export FILE` writes the page as one file for an
  owner on another device, who downloads the decisions file.
  What was given at the gate holds for the design it was given on: when `ui-design` runs again after the run passed
  the gate (a hard stop such as a secret or a blocked output), it is dropped; ruling R50 holds for other gates. What
  a person gives with a rejection at the gate itself is kept, as at any gate.
  The page's decision ids name the design (`ui-r<n>-`), and a file of another design is refused (a send-back holds a
  reason only, which names none). Over saved choices, only `--decisions` gives a different verdict. The page refuses
  choices whose file would be over the 64 KiB `ygg run approve` reads. A UI gate that is or will be skipped is no
  approval point for the owner-citation check.
  Neither the prototypes nor the saved choices are trusted. The page's address holds a key, new each time, that
  reads the page and saves; the frames hold another that reads the prototypes only. A request must name the server
  as `127.0.0.1` or `localhost` with its port; a save also needs the page's own `Origin`, the key in a header and a
  JSON body of 64 KiB at most. Each prototype is served as a sandboxed document with no origin and no script, which
  loads only the design's files (`Content-Security-Policy`), and every file served is built in memory from the kept
  output and the design input, each checked against its hash: no request reads the disk.
- Stops a land or a pointer move that changes a guarded path at `guardrail-change`. An approval covers the guarded change
  that the stop showed (`guard_shown` in `run.json`, a hash of the paths, modes and contents): when it is another one by
  the time of the land or the move, the run stops again. The branch with main merged in is the checkpoint of a land that
  waits, so main may move meanwhile. A move asks its guard before its checks and once more before it commits.
  The stop gives the `git diff` command that shows the change; for a move, `refs/ygg/<run>/shown/<node>` keeps the tree
  it shows until the move is made. An approved guard stays approved over a `shrink-guard` stop of the same move while
  its change stays the same. A move refuses changes that others staged, staged submodules too, before its checks and
  after them. Odin's git reads the objects as they are stored, never a `refs/replace` of one, and so does the command.
- Repeats a task shape for every ready task (`foreach`), in the leaf and the realm of the task. A
  merge gate or pointer move that refuses the work's checks sends it back into the loop that made it
  (`back_to`, a few times). An unattended run gives up a task whose loop gave up, keeps its work on a
  ref, and goes on with the tasks that do not depend on it. A config that says `gates: { escalation: stop }`
  keeps the task: the run stops at that loop for a person, as a run of the other modes does.
- Takes up a given-up task again (`ygg run retry`, spec §7.3; `engine/taskretry.go`). `Retry` sets the task, and each
  task blocked only because of it, to do; gives the task's loop a new set of attempts with no finding, numbered on
  from the ones it had; keeps the reason as the loop's rejection, which its reviewers read as the operator's ruling;
  and logs `task_retried`. It moves no position and
  clears no stop but `part-done`. The walk does the rest (`nextTodo`): at the edge of a task it goes back to the first task that is
  to do, and it passes a task that is done, so a retried task is built after the task in hand and no done task is
  built again. In a run that had ended, the nodes after the tasks run again; `Retry` first copies what they wrote
  (the kept outputs, `score.json`, the grader's log, `record.json`) into `earlier/<n>/` of the run folder.
  `run.OpenForRetry` opens a done run as one that goes on, and refuses all that a resume refuses. A task given up
  again keeps the work of each time: `refs/ygg/<run>/blocked/<task>`, then `<task>-2`. With `escalation: stop` the
  task that gives up again is not given up: the run stops at its loop for a person.
- Takes the work of a given-up or disputed task off the leaf's `main` only when `main` stands exactly where the task's own lands
  put it, and back to where it was just before the first of them. Each land is saved in `run.json` (`task_lands`) before it moves
  `main`, so one that was stopped is known too, and no person is blamed for what it did to `design/`. The leaf's record of its last land (`landed`) goes back to what it was when the task
  started. A `main` that holds none of the task's work stays as it is. From anywhere else nothing moves: the run fails, lists the
  task's commits on `main` and the others that came since, and goes on with `ygg run resume` once a person has taken the task's commits off,
  with `git rebase` or `git reset`; after a `git revert` they are still there. A commit of the task that a person rebased, or whose message a person
  amended, is known by its change (`git cherry`). The limit: one whose content was changed too, by an amend or a squash, is not seen.
- Runs a loop on typed answers and typed checks (change typed-boundaries). `loopSteps.Implement` and
  `loopSteps.Review` read the implementer's `ygg.implement/v1` answer and the reviewer's `ygg.review/v1` report
  through the output channel, as every node does: asked for once more when it does not validate, and kept in
  `outputs/<session>.json`. The ladder's checks are typed (`checks.Spec.Typed`, ruling R28) in a sandbox; on the
  host a command takes no environment, so there a check writes no typed result. A failing check gives one
  finding per failure its `ygg.check/v1` result lists, with the test's id and place, or the one finding
  `check-<name>-result` when it lists none, is missing or contradicts the exit code. How the checks last ended
  (each check's pass, the tests that failed and the tests that passed) is kept in the loop's record in
  `run.json` (`LoopRecord.Checks`), and every session after them reads it as `check_results`, the same after a
  resume. Exec nodes, generators, host runs and the deps bump run their commands untyped.
- Keeps a record of each check of a loop's ladder that passed (change checks-run-once, CO-T01), in the leaf's
  `LeafRecord.Checked` in `run.json`: the check, the commit, the leaf's `main`, the realm's hash, the run's design
  hash, the commit the project records for the consumed contract, the loop node, its attempt and the end time. Only
  the records of the leaf's last checked commit stay; a check that fails, or whose service did not answer, loses its
  record. A land whose `merge` node says `recheck: changed` (CO-T02) reads them: when the merge made no new commit
  and a record of every check of its list matches the head, the leaf's `main`, the realm's hash, the design hash and
  the consumed contract's commit, less than 24 hours old, it runs no check (`merge.Spec.Kept`). Any doubt runs every
  check, and the pin on the checked commit and the `update-ref` on the old `main` stay. Its `node_finished` note
  names the commit, the loop and the attempt. Every land sets `LeafRecord.Landed` to the commit it landed. A move
  whose `pointer` node says `recheck: changed` (CO-T03) runs no leaf check when it moves to `Landed`
  (`pointer.Spec.Check` nil), and says so in its `node_finished` note; it still runs the acceptance checks, the
  routing indexes, the judged-commit check, `Leaf.Guard` and the shrink guard.
- Runs the scenarios that are due as the last rung of a loop with `scenarios: true` (change
  binding-contract-and-scenarios, CS-T15, `internal/engine/scenarios.go`), after the leaf's checks and before the
  reviewers. `dueScenarios` reads the tasks' `scenarios` in build order: the scenarios whose naming tasks are all done,
  and those for which the loop's task is the last naming task not done; never one whose naming task was given up.
  With none due the rung is skipped: it passes, starts no sandbox, and its `check_result` line says
  `scenarios: skipped`. Otherwise it runs the check of the one realm whose `pack.yaml` has `scenarios`
  (`Setup.ScenariosRealm`), typed, in a snapshot sandbox of that realm (`snapshot/<loop>/<realm>`), the task's leaf
  at the attempt's commit and every other leaf at the commit the project records, within the loop's
  `scenarios_timeout`, which the graph's `scenarios-timeout` sets (Gungnir's `DefaultScenariosTimeout`, 15m, when it
  is unset; the graph map shows that default as implied). The check is given `YGG_SCENARIOS` (`docs/scenarios`, where Odin publishes the scenarios), the due ids as
  `YGG_SCENARIO_TAGS` (`@S01 or @S02`) and the binding contract's variables. Each failing scenario is one finding;
  a service that did not answer uses no attempt, as for any rung. The rung keeps no record for the land
  (`LeafRecord.Checked`). Each attempt gets a new snapshot in the same sandbox, which stops when the loop ends,
  however it ends (`downScenarios`, `Run.DownSandbox`), so one loop's runs at a time. The due ids are in the order
  the plan first names them. The input `scenarios` (`scenariosInput`, CS-T16) writes the feature files that hold
  a scenario the task names, as the scenarios step wrote them, into the session's input folder of the leaf
  (`.ygg-inputs/scenarios/` for the implementer, the reviewer's own folder for a reviewer), and no other file; it
  names them, the task's ids and those that will run. Nothing of it is committed: the folder is one git ignores, and
  Odin removes it after the session.
- Finds the scenarios by the node that writes `ygg.scenarios/v1`, never by a node id, as it finds the binding
  contract (CS-T16, `internal/run/scenarios.go`). When the graph loads, `checkScenarios` refuses a graph with two such
  nodes, and one with none in which a loop has `scenarios: true` or a session declares the input `scenarios`.
  `Setup.checkScenariosRealm` refuses a graph whose loop has `scenarios: true` when the build realms the run can make
  its leaves from (`BuildRealms`: the loaded realms with a leaf recipe and the realm store's, not the project's leaves,
  which a kickstart run's `init` makes later) hold no `scenarios` block, or more than one.
- Gives the scenarios step, the session that declares `scenario_steps`, the step patterns of the realm whose leaf runs
  the scenarios (`scenariosRealmFor`: of the realms of the project's leaves and of the leaves of the spec it reads,
  the one with a `scenarios` block), in its prompt. Its scratch workspace holds `inputs/scenario_steps.txt`, the
  realm's file as it is, and `inputs/contract.yaml`, the binding contract's OpenAPI text, the files `ygg-submit`'s rules
  of the scenarios read (`writeScenarioInputs`). `promptFor` empties `inputs/`, so both are written after it, on
  every try, a reseed included. Odin checks the step's answer itself (`verifyScenarios`): Gungnir's `CheckAnswer`,
  with those patterns and the binding contract's operation ids, refuses a step line no pattern matches and a call of
  an operation the contract lacks, and the session is asked once more with the problems, as for an answer that breaks
  its contract.
- Reads the plan against the run's scenarios (`scenariosReadiness`, CS-T16): when a node of the graph writes
  `ygg.scenarios/v1` and the run kept its answer, readiness gets Gungnir's `WithScenarios`, beside `WithContract`,
  with the scenarios as `Scenarios.Read` gives them and the web leaf, the one leaf of the project or of the leaves file
  whose realm runs the scenarios. A scenario no task names, an id that is no scenario, a `@browser` scenario no task of
  the web leaf names, a scenario whose last naming task comes before the builder of an operation it calls, and a call
  of an operation the contract lacks reach the planner as readiness problems. The web leaf is Odin's to find: none
  (`schema.ErrWebLeaf`), two realms that run scenarios, or two leaves of that realm fail the tasks node.
- Publishes the scenarios as their own view: a `publish` node whose source writes `ygg.scenarios/v1` writes each
  feature file, as its bytes, to `<to>/scenarios/` (`docs/scenarios/` for `to: docs`), and commits them as it
  commits every published document. A new set replaces the folder whole: a file git tracks there that the new answer
  lacks is removed in the same commit (`staleScenarios`). The scenarios rung reads that folder (`scenariosFolder`).
  The `scenarios` approval point stops by mode (stop, stop, auto). Its page (`scenariosGateSection`) shows the binding
  contract beside the scenarios, each feature file whole, and the closing summary of the scenarios step's last
  session, `State.Summaries`, which the adapters keep from the session's final answer (its first 1000 characters):
  a file answer carries no notes, so a rule of the spec the step left out reaches the approver there.
- Lists the scenarios that never ran in the run's record, `scenarios_not_run` (CS-T16, `internal/metrics/scenarios.go`),
  on every run of a graph with a node that writes `ygg.scenarios/v1`, as an empty list when none is waiting or given
  up; a graph with none has no field. Each scenario the plan names gets one item, in the order the plan first names
  it: `given-up` with the first naming task in plan order that was given up, or else `not-reached` with its last
  naming task when that task is not done. The retrospective's `record` input says each in words, with its task, and
  says that the list is not final when it holds a `not-reached` item and the run is not done (`scenariosNotRunBody`).
- Settles a disputed contract (CS-T17, spec §7.1, §7.3, `internal/engine/contractdispute.go`). An implementer's
  `blocked` answer with `contract: true` (`loopSteps.disputes`), in a run whose graph writes a binding contract, makes
  its loop's escalation `contract-disputed` in place of `implementer-blocked`; its record and its `escalation` line
  carry what the implementer said. An unattended run gives the task up with that reason, as for any loop that gave
  up. Every other stop waits for a ruling: the stop takes no approval and no `--overrule`, and `ygg run reject` at the
  loop, whose reason is the ruling, copies what the contract and scenarios steps wrote into `disputes/<n>/` of the run
  folder, gives both steps the ruling and the implementer's words as their `rejection`, records the ruling in
  `State.Dispute` and moves the walk back. While it is set, the walk (`ruleStep`) runs only the node that writes
  `ygg.contract/v1`, the node that writes `ygg.scenarios/v1`, their `publish` nodes and the `scenarios` gate, all
  found by output and kind, never by id, and passes the others. It reads no output to find them: a contract step that
  answers blocked after a ruling stops at its publish node's `external-input`, as outside a dispute, and the person's
  answer runs it again with the ruling still in its rejection (`rulingAnswer`). The gate's page adds what the ruling changed
  (`rulingSection`): the dispute, the ruling, and the contract and each feature file as they were before it. The plan
  is not written again, so at that gate readiness reads the kept plan against the new contract and scenarios, as the
  tasks node does (`rulingReadiness`, `readPlan`). Its problems go on the page in their own section
  (`Dispute.Unready`); while there are any, the gate stops in every mode, unattended included, and takes no approval.
  A rejection of the gate while the ruling is in hand runs both steps again, with the ruling, the reason and the
  problems (`rejectRuling`). While any problem stands, neither the page nor `ygg` offers an approval. A graph with no
  `scenarios` gate never applies a ruling unseen: once the ruled nodes ran again, the walk stops at the disputed loop's
  escalation again (`stopForRuling`, `Dispute.Page`), in every mode and with no auto-pass, on a page with the contract
  after the ruling, the same section and readiness; its approval applies the ruling (`approveRuling`), refused while
  readiness finds problems, and its rejection is a further ruling. Once a person approves, `finishRuling` puts the task's leaf back to where the task started (its work kept on
  `refs/ygg/<run>/disputed/<task>`), writes the new contract into the API leaf's contract and the web leaf's copy on
  their mains, which the project records (`copyContract`, as `init` does), and starts the task again: it is to do,
  its loops get a new set of attempts (`startOver`, which `ygg run retry` uses too) with the ruling as their rejection,
  and the walk goes back to its first node. Nothing else runs again: the plan and the tasks that are done stay. A
  ruling that fails partway fails the run on the loop, and resumes safely: the leaf is put back once (`Dispute.Back`),
  and a leaf already written is finished, not written twice.
- Asks every reviewer of a loop in each attempt that passes its checks (change review-loop, spec §9.5), in the
  graph's order, whatever a reviewer before it found: the next attempt's `open_findings` holds the findings of
  all of them at once. The loop passes when no blocking finding is open after the last. The loop's state in
  `run.json` says which attempt each reviewer last looked at (`looked`), so a run that stops in the middle of a
  round (a cap, a quota, a restart) runs the checks again and asks only the reviewers that have not answered in
  that attempt. The same holds after a rejection of a `reviewer-blocked` or `reviewer-unreadable` escalation.
- Says, in the gate file of a loop that gave up, what each source has seen (change review-loop, spec §7.3). Each open
  finding has the attempt its source last looked at: for a reviewer its `looked`, for a check the last attempt it
  ran in, which the loop's record keeps (`LoopRecord.CheckRan`), because the ladder stops at the first check that
  fails. The findings whose source did not look at the last attempt stand under their own heading, since that
  attempt may have repaired them. The file names each reviewer that has not looked at the last attempt, and where
  an approval is offered it says that the work then goes on without their look. A loop whose last attempt passed
  its checks has none of the three. For a state written before these fields, the file says that the record does
  not hold the attempt.
- Settles a disputed finding with a check (change disputed-findings, ruling R23). Jormungandr's loop settles
  each dispute on this attempt's check outcomes: it holds only when the named check ran in this attempt and its
  typed result lists the test among the tests that passed, and not among those that failed. `Record` writes
  `finding_overruled` for a finding that was overruled and, for a dispute that could not be used, a
  `dispute_ignored` line. A dispute no check of the loop can settle stops the run at escalation with the reason
  `finding-disputed` (exit 3, like `attempts-exhausted`); the gate file shows both sides and `ygg run approve`
  accepts the implementer's side. `ygg view status` lists every overruled finding with the reviewer's claim, the
  implementer's evidence and the check run.
- Lets a person overrule a reviewer's finding with a rejection (change review-loop, spec §4.6,
  `RejectOverruling` in `internal/engine/gates.go`). `ygg run reject RUN GATE --seen CODE --reason TEXT --overrule ID[,ID]` names
  open findings of the loop the rejection sends the work back to: the loop that gave up, whatever its reason, or
  the loop a gate runs again. Every id is checked before anything is written. An id that is not an open finding
  of that loop, a finding of a check (its id starts `check-`, or its source is a check of the loop), an id given
  twice, and a gate that runs no loop again each refuse the rejection, with the run's state and ledger as they
  were. The CLI refuses `--overrule` without `--reason` and with `--decisions`. Then Jormungandr's
  `Book.OverruleByPerson` closes each finding as overruled, with the reason as its proof, and `Record` writes a
  `finding_overruled` line whose note starts `overruled by a person:`. The implementer's `open_findings` does not
  hold the finding, and the reviewer's repeat of it at the same location does not reopen it; another location
  does. A gate's rejection starts its loop over with a new record: the findings a person overruled in the old one
  go into the new one, at every rejection of that gate, so the ruling holds. `ygg view status` lists them on lines that
  start `overruled by a person:` and the run report under "Findings a person overruled", apart from what a check
  overruled. The gate files name the flag where a rejection goes back to a loop.
- Stops for a person when a loop's agent says it could not do its work. An implementer that answers `blocked`
  ends its attempt before any check or reviewer, and the loop escalates as `implementer-blocked` with the
  reason; a reviewer that answers `blocked` twice in a row escalates as `reviewer-blocked`. Each reason has its
  own words in the gate file. A rejection gives the loop its attempts again, with the reason as the implementer's
  `rejection`; for a blocked reviewer or one whose answer can't be used twice (`reviewer-unreadable`), the reason is
  that reviewer's `rejection`, and the checks and the reviewer run again on the same work. A loop and each of its
  reviewers must declare `rejection`. An approval accepts the work as it is; `reviewer-unreadable` takes a rejection
  only.
- Does not judge the work on a check whose service did not answer (change review-loop, spec §9.5 and §7.3). A check
  of the ladder that failed with a typed result whose failures are all of the kind `service` (gungnir's
  `CheckResult.ServiceUnavailable`, read from the result gleipnir's `checks.Result.Typed` holds) is Jormungandr's
  `Unavailable` outcome, with the service in the check's words (`unanswered`). It raises no finding, keeps nothing
  for the sessions' `check_results` and uses no attempt; its `check_result` line says in its note that a service did
  not answer. The loop asks for the check once more in the same attempt, and that run overwrites the first one's
  log. A result with a failure of another kind beside it, and one that is missing or contradicts the exit code, are
  failures of the work as before. When the service does not answer the second time, the loop escalates as
  `check-unavailable` (exit 3): the record names the check and the service (`Escalation.Check`, `.Service`), and the
  gate file says where the check's output is. `ygg run approve` is refused, at the command line and in
  `engine.Approve`: a check that did not run has passed nothing. A rejection runs the checks and the reviewers again
  on the same work, in the same attempt, and not the implementer; its reason is kept in the ledger and goes to no
  session, and the loop gets no attempt it did not have. An unattended run gives the task up as for the other
  reasons, or stops with `gates: { escalation: stop }`. The checks of a merge gate and of a pointer move are not
  the ladder's: they are untyped, and a service that is down there still reads as a failure of the work.
- Gives a person's ruling on a loop's work to its reviewers as well as its implementer (change given-up-tasks, spec
  §7.2). In the `rejection` input of each reviewer, under the heading "The operator's ruling", is the reason that
  sent the work back to the implementer: a rejection at the task's gate, or at the loop that gave up. The answer to
  a reviewer's own block stays that reviewer's alone. The note of an approval at a loop that gave up is kept
  (`State.Rulings`, by the loop's id), and every session of the loop reads it under the same heading when the loop
  runs again, as after a rejection at the task's gate. Both go when the loop passes (`dropLoopReasons`), as the
  implementer's reason does; the note goes too when the run goes back past the loop, to a node before it. The gate
  file of a loop that gave up says where a reason and a note go.
- Says when a person gave a loop's reason or note (change review-loop, spec §7.2; backlog B-262). The state keeps,
  beside the text, the loop's attempt before which it was given (`State.ReasonsGiven`, `State.RulingsGiven`): the
  attempt the loop stands at for a rejection of a loop that gave up, attempt 1 for a loop that a rejection at the
  task's gate starts over, and the attempt after the one the loop stands at for an approval's note. The first
  attempt after the decision reads the text as a rejection of the last attempt, with the attempt's number. A later
  attempt reads it as an earlier ruling: the implementer is told to repair every finding that is open now and to do
  what the person asked only where the work does not do it yet, and a reviewer to judge the work as it is now. A
  text with no attempt, from a state written before the fields, reads as it did, in every attempt.
- Runs git on the host through `internal/git` alone, and no git command of Odin starts a hook, wherever it is set: every event of
  githooks(5) is switched off by its own setting, `hook.<event>.enabled=false`, beside `core.hooksPath`. A git before 2.54 has no
  hooks in its config and ignores the setting. Git 2.54 has them without the setting, so Odin refuses to run it and asks for 2.55.
  A test compares the list with the documentation of the installed git, so an event that a later git adds fails there.
  One exception: when git pushes to a repository on the same machine, that repository's own hooks run on the receiving side, since
  git drops these settings there. `ygg run push` is the one command of Odin that pushes.
- Puts the task's diff in every task reviewer's prompt (change review-diff). A read-only reviewer has no shell, so
  it cannot run `git diff`. Odin records the leaf's commit in the loop's record (`LoopRecord.Base`) when the loop
  starts, keeps it across resumes (a state without it records the leaf's commit when the loop next runs), and
  a reviewer that declares `change` gets it as that input: the files with their line counts, then the
  patch from the base to the leaf's commit. Host git computes it with hooks, external diff drivers and text
  conversion off, so nothing in the leaf runs. The patch is filled greedily up to `maxChangeBytes` (200 KB): a file
  that does not fit is left out whole and named, and later files that fit are shown. A binary file (a NUL byte) is
  named, not shown. A diff that cannot be computed gives one line and a `loop_attempt` line `change not computed:`;
  the review goes on. Scratch reviewers outside the loop do not get it.
- Shows a reviewer's later look what changed since its last look (change review-loop, spec §4.6). The loop's
  record keeps the commit that each attempt left in the leaf (`LoopRecord.Commits`, `commits` in `run.json`). With
  the attempt each reviewer last looked at (`looked`), it gives the commit each reviewer last looked at (`lookOf`).
  On a later look the `change` input holds, after the task's whole change and under the heading "Since your last
  look", the diff from that commit to the leaf's commit, with the attempt and both commits named. A first look has
  no such part, whichever attempt it is at. Where no file changed since, the part says so.
  - The two parts share the one cap of 200 KB: the part since the last look is filled first, and the whole change
    has what is left and says so where it leaves a file out.
  - A diff since the last look that cannot be computed gives one line under the heading and a `loop_attempt` line
    `change since the last look not computed:`; the review goes on.
  - A rejection at a loop that gave up and a refusal that reopens a loop keep the record, so the next look is a
    later look. After a rejection at `check-unavailable` the reviewers look at the same attempt: one that had not
    looked at it reads what changed since the attempt it last looked at, as it would have before the stop.
  - A rejection at a gate after the loop and `ygg run retry` start the record again, so each reviewer's next look is
    a first look. That holds too when the new record keeps the findings a person overruled. So is a look where the
    record has no commit for the attempt: a state written before the commits were kept.
- Bounds a reviewer's later look by the lines that changed since its last look (change review-loop, spec §4.6,
  `internal/engine/laterlook.go`). The rule is Jormungandr's (`Book.ReviewLater`): a finding first raised on a
  later look keeps its severity when it is a blocker, or lies in a changed line or within three lines of one, and
  is kept as minor otherwise. Odin gives the lines (`loopSteps.Changed`):
  - It reads the same look as the `change` input (`lookOf`) and asks host git for the diff from that commit to the
    leaf's commit with no context (`--unified=0`, the options of `diffArgs`). `changedLines` reads the new side of
    each hunk. Where a hunk only takes lines away, the lines beside the gap count. A file that was removed has no
    line.
  - Each file is given under the name git has for it and under that name with the leaf's folder before it, since
    a reviewer writes either.
  - Where the look has no commit, the change is not known and the look is not bounded. A diff that cannot be
    computed is not known either, and a `loop_attempt` line says `lines changed since the last look of <reviewer>
    not computed`.
  - The `finding_raised` line of a finding kept as minor has the severity `minor` and a note that starts "given
    major, kept as minor (a later look, outside what changed since the last): ". The loop's record keeps what the
    reviewer gave (`given` in `run.json`).
- Takes a person's gate decisions as data (spec §7.2, change typed-boundaries, `internal/engine/decisions.go`).
  `ygg run approve RUN GATE --seen CODE --decisions FILE` and `ygg run reject RUN GATE --seen CODE --decisions FILE` read a `ygg.decisions/v1` file
  (a regular file, never a symbolic link, at most 64 KiB, no key twice in one object): decisions under ids the operator chooses and keeps across
  runs, answers to this run's design's open questions by their ids, and for a rejection the reason, which it needs
  and an approval may not hold. `--note TEXT` is shorthand for a file with one decision under the next free id, `note-<gate>`, then
  `note-<gate>-2` and on (ruling R47, so a gate met again can take a new note), and
  `--reason TEXT` for a file with only the reason; each is one line (the rule of `ygg-proof-run.sh`), and a file
  with a shorthand is refused. A note or decisions reach only the stages whose input lists `decisions`, so `Approve` at the
  plan gate refuses them when no node after the gate reads decisions (the plan stands as written; a rejection with a
  reason is what changes it), and the gate file says so before the person decides; at the other gates with no such
  reader a note is kept in the ledger and read by no stage. `Approve` and `Reject` check what is given before anything is recorded: the contract
  (unique decision ids, a note of at most 4 KiB); each answer names an open question of a design the run kept,
  once (ruling R45); and a decision id already kept, at any gate, is given with its text or not at all ("decision X
  was already given as …; give a new id", ruling R46(3)). The `gate_approved` or `gate_rejected` event carries the
  file as one line of JSON in its note; `ygg run report` shows it as its ids and its reason's first line.
  At a gate node the decisions and answers are the product owner's, kept in `State.Decisions` as
  `{gate, decisions}` in the order given; a gate met again (a `back_to` return past it, a rejection there and then an
  approval) adds what is new to what it was given, an answer given again replacing the earlier one, and nothing given
  keeps it. At any other stop they stay on the event. A session that declares `decisions` gets every gate's decisions and then
  their answers as the lists of `ygg.decisions/v1`, each with its id and its gate, an answer with its question.
  Every stage that runs again after a person decided (a gate's or a loop's rejection, the secret-scan stop, a
  blocked output) gets as its `rejection` what they gave, rendered by one function (`rejectionText`): the reason,
  each decision with its id (under "The product owner's decisions" at a gate node, "What the person said" at any
  other stop), each answer with its question, every field made safe. A rejection that goes back past
  gates drops their decisions; a resume keeps them from `run.json`.
- Checks that the spec cites every owner decision (design §4, `internal/engine/ownercheck.go`). Right after an
  agent node keeps a `ygg.spec/v1` output, before the conformance review, the ids of every decision in
  `State.Decisions` must each be cited by one of the spec's decisions or deviations. A spec that misses some goes
  back to its own node once, with "the spec does not cite the product owner's decisions IDS: cite each in a decision
  or a deviation" as its `refusal` and a `node_returned` event (`State.Returns` counts it; a rejection that runs the
  spec again starts it over). A node's `rejection` and `refusal` are dropped only once its output passes the check,
  so the spec run again still has the person's reason. A second miss stops the next gate in every mode, whose file lists the ids under "Owner
  decisions the spec does not cite"; with no gate after the spec, the node fails. A blocked spec is left to its
  publish, and an open question with no answer stays allowed. A spec node that does not declare `decisions` and
  `refusal` is refused when the run starts.
- Starts each leaf's sandbox on its realm's stack, with the services `services.For` gives the leaf (spec
  §6.1, §9.2, §9.4): for its realm and the realm of each leaf it consumes, the runtime realm's provider of
  each need, under the name it has in the runtime realm's pack, and the services an older pack names itself.
  `For` takes the umbrella and a loader of realms and reads no run's state, so a command with no run
  can use it too, as `ygg project deps bump` does. The wiring's `needs` edges come from it too. `ygg sandbox build`
  (`--all`, or `--realm` for a realm that names services) pulls the service images of a realm with no stack,
  the runtime realm's. A realm's stack is an image pinned by digest or one that `ygg sandbox build` builds
  from the realm's own build context (change realm-content); the tag is a hash of the context.
  `ygg sandbox build` builds each stack with the factory layer on top of it.
- Counts a sandbox that is gone but for a volume as stopped (`sandbox.OnlyVolumesLeft`), since nothing uses that volume:
  its record in `run.json` is cleared, `sandbox_down` is logged, and the operator gets one warning with the volume
  (`run.VolumeWarning`), from `Run.Warn` in a run, a resume, a grade and a release, and from `ygg project deps bump`,
  `ygg run clean` and `ygg run rm` too. `Advance` hands on what the start of the run warned of, and `ygg` says the
  warnings also when `Advance` returns an error. It fails none of them. Any other failure beside it is a sandbox that did not stop.
- Runs a pointer move's acceptance checks, when the run has a sandbox, in a sandbox that holds a snapshot
  of the umbrella that lists the leaf: its committed files and those of each leaf that it lists itself, at the commits they are on, in a
  plain folder with no git directory (`run.MoveRunner`). A project that the umbrella lists is an empty folder there. So the check of a leaf
  of a project below judges that project alone, and paths in the sandbox start at it; the gate, the ledger and the messages have them from the
  project of the run. The scenarios check of a loop, the input `project`, the grade and the release have the whole tree, with the files of
  each umbrella. Each leaf realm of that umbrella that defines the check runs it, in realm-name
  order, on its acceptance stack and with the services `services.For` gives every leaf of the umbrella, in
  a snapshot of its own at `snapshot/<node>/<realm>`; the first failure is the move's, and a project where
  no realm has the check is refused. Before the first task, the tasks node refuses a plan with a task that could not land where it works
  (`checkMoves`): in an umbrella where no realm has the check, and in a project below also when the pointer node has `generated` files, which are made
  for the project alone, when a `pointer-contract` gate judges the move, which reads the index of the leaf's own umbrella alone, or when the
  move has the scenarios check, whose files are the project's. The start of a run asks the same for each project below and prints a
  line for one that no task can be in (`NoTaskBelow`), since the refusal comes after a paid plan. A node outside the tasks that names such a
  leaf fails where it runs, for the indexes (`shipRouting`) and for the gate (`contractJudgement`). What a leaf's working copy holds beyond its commits never reaches it.
  A realm whose leaves keep a copy of an API's contract (`leaf.contract_copy`) is one of websites, and its check runs
  once for each of them at every move, in the order of their paths, whichever leaf moves (`run.MoveRuns`, change
  changes-across-repositories): with the command of the leaf's shape, the leaf's path from its umbrella in `YGG_WEB_DIR` and that of the
  one API it consumes in `YGG_API_DIR`. With several websites, each has a snapshot at `snapshot/<node>/sites/<leaf>`, a
  log and a `check_result` line that name it, and its sandbox stops before the next website's starts. A snapshot is removed
  once its website passed and its sandbox stopped, and stays after a failure, which names the website and says how many
  were not checked yet. A website that consumes nothing, of a realm whose check has no command of its own for one, is
  refused at the start of a run when the project has a leaf at `repos/api`, where such a check looks for an API. So is a
  website whose `consumes` names several APIs, or none, unless it names `repos/api`. With none, a realm without that
  command goes on as before. When `init` makes the leaves, the same is asked of them before any is made.
  `acceptance: [..., scenarios]` names the scenarios check, which a realm defines with its `scenarios` block,
  not with its `checks` (`run.DefinesAcceptance`, CS-T16). It runs the realm's scenarios check, untyped, with the
  ids due at the move in `YGG_SCENARIO_TAGS` and the published folder in `YGG_SCENARIOS`, within the time limit of
  the task's scenarios loop (`moveScenarios`). The ids due are `dueScenarios`'s: those whose naming tasks are all
  done, the moving task counted as done, and none given up, so the move runs the scenarios its loop ran. With none
  due, it logs `scenarios: skipped` with the note `no scenario is due`; with no sandbox, the move fails.
- Reads every agent session's output through one channel (change typed-boundaries): the document the
  session handed to the `submit` tool, or else its whole final answer as exactly one JSON document, decoded
  against the node's contract. An output that does not validate is asked for once more, in a new session told
  each error; a second one fails the node. A session that reached its turn cap without handing back its output
  (`turn-limit`, which the adapters report with its last text as its notes) is refused the same way: its
  `output_refused` line names the cap and has the note `turn-limit`, and the new session is told, under "Your
  earlier session ran out of turns", its notes (cut to 16K characters, in a code block they cannot close) in
  place of errors it did not make, as a record of the work and not as instructions; a repair that reaches its cap
  too fails the node. A node with no `max_turns` of its own is capped at the turns the run's caps still allow: it is
  told no budget, and its `output_refused` line names that cap. Nothing is read out of prose. The output that validated is kept in
  `outputs/<node>.json` of the run folder, with its hash in `run.json`, and a later stage reads it from there.
  A run started before this change keeps no outputs, and a resume refuses it.
- Reads the design-conformance verdict (the `ygg.conformance/v1` output of a scratch reviewer that reviews
  another scratch agent's output, which it reads as its input) and gives it to the spec gate: a deviation
  stops the gate in every mode, with the proposed amendment in the gate file, and so does a verdict that says
  the reviewer is blocked, with its reason (spec §4.2, §4.6). A gate file also shows what a person decides on
  there: the open questions of a design, and the verdict and the items of a reuse review, of the nodes since
  the gate before.
- Builds every session's prompt from the inputs its node declares (change typed-boundaries, `promptFor` in
  `internal/engine/prompt.go`): the role's prompt file and its skills, as they are; for a scratch node, a note on
  its workspace; one section `## Input: <name>` for each input, in the declared order; then how to hand back the
  answer (`jormungandr.AnswerInstructions`, or a reviewer's `ReviewRequest`), through `submit` when the role's
  adapter has it. A session of a node with its own `max_turns` is told its turn budget after that
  (`jormungandr.TurnBudget`), with the cap it is given: its `max_turns`, bounded by the turns the caps still allow
  (`turnsFor`), which the session adds when it starts, so a repair session is told its own. The brief passes as it is, but for a code fence it leaves open, which is closed. Every other input is rendered from its typed value (`inputs.go`): an
  earlier node's kept output field by field in its schema's order, under `### <field>`, a list of strings as
  bullets and anything nested as a JSON block; the task with its text and its contract whole, the contract in a
  fence no run of backticks in it can close; the change, the open findings and the check results from the loop;
  the date from Odin's clock (`Setup.Clock`). No line of a field's text can start a heading, front matter or an
  HTML block: one that starts with `#`, `---` or `<`, after any blockquote or list markers, or that underlines, is
  indented four spaces,
  and a fence it leaves open (read as CommonMark reads one) is closed. Prompts, views and gate files share this
  one rule (`internal/mdsafe`). A view then passes one more step, the view layout, in `internal/views` and not in
  `internal/mdsafe`: it changes only the Markdown layout of the rendered view, so that the view passes the umbrella's
  markdownlint. Prompts and gate files never pass through the view layout, so their text stays as it is today.
  A declared input with no value fails the node before any session; `decisions`, `rejection`, `refusal`,
  `open_findings` and `check_results` may be empty, and say "None.". An input over 96 KiB goes to a file the
  section names: `inputs/<name>.md` in a scratch workspace, and in a repo `.ygg-inputs/<name>.md`, which the repo's
  git ignores by a rule in its git dir (`git.Repo.Exclude`) and which Odin removes after the session, before the
  checkpoint, and on every other way out (ruling R36). A loop with no base commit gives its reviewers a change that
  says so. A scratch workspace holds `out/` and those files, and nothing of the project. A loop's
  sessions declare its own sources (`change`, `open_findings`, `check_results`) wherever the loop is (ruling R37),
  and get exactly what they declare. A foreach body's input that names a body node names the task's copy of it.
- Checks the graphs with `ygg doctor`: each pack in `graphs.dir` must load, hold a graph and have the
  name of its folder, or `--graph <name>` could not find it. When `graphs.dir` is `realms.dir`, a pack with
  no graph is a realm and is not an error. It warns when `factory.yaml` has no `graphs`
  section, since a project can then not pin a graph.
- Counts every session's usage, a failed one's too, in the run and in a daily spend journal outside
  any project, under the operator's project for a run in a copy, and stops the run at the hard approval point `budget-cap` before a session would start
  over a cap (spec §7.4). Pauses the run when the provider takes no more requests for now (spec §12; §Gateway for how a run with a gateway reads that).
- Grades a build (spec §11, change benchmark-split). The `grade` node is the last node of a graph but the
  retrospective. With no `grader` section in `factory.yaml` it is skipped: the node finishes with the result
  "graded: skipped, no grader in factory.yaml", the run goes on, and the record holds no grade (ruling R63).
  Otherwise it stops every sandbox first, exports the committed files of the project as `/app` (with, for each leaf
  that holds an executable `release.sh`, its release at `.ygg/release/<leaf path>/`, see below), and runs the
  hidden suite of the task in a container of Gleipnir's `Grade`: no network, `/app` read and write, `/tests` read
  only, one empty folder for the suite's own logs, and no other mount. It checks the task first (`task.toml`, the
  hash of `instruction.md`, the suite version, the retired mark, the suite's `manifest.json`) and refuses with
  `grade_refused` and a reason, before it builds anything. It gives each attempt a random key (16 bytes, hex),
  which the container gets as `YGG_SCORE_KEY`, and reads the scores from the container's stdout: the one line
  `ygg-results/v1 <key> <report>`, the Playwright JSON report on a single line. The app shares the container and
  can write to the logs folder, so Odin never opens it. A line without the key is ignored; no line with the key, or
  two or more, or a line that is not a report, is a failed grade (`GradeFailed`: no `score.json`, a resume grades
  again), never a score of 0. The key is in no event and no state; it can stay in `grade.log`, which is `0600` and
  never for an agent. It joins the manifest and the report and writes `score.json` to the run folder and nowhere
  else. Fail-to-pass scenarios decide the reward, by category and weight. Pass-to-pass scenarios are reported and
  never change it. An agent never sees the suite folder, `score.json` or the container's output. `ygg run grade
  <run-id>` grades a done run that has no grade node or whose grade was skipped, or grades again, and needs the
  `grader` section; `--task` names the task when the brief of the run is not the `instruction.md` of a task.
- Adds the release to the export. A `Releaser` builds the release of each leaf with an executable `release.sh`,
  and Odin copies it to `.ygg/release/<leaf path>/` (for example `.ygg/release/repos/api/`) in the export only: a
  release is never committed to the project or a leaf. `ygg run grade` and `ygg bridge` build it in the project's
  acceptance sandbox: the acceptance stack of the realm that defines an acceptance check the graph runs
  (midgard-react's, which holds Node and Go), over a snapshot of the exported commits (`snapshot/release/<realm>`
  in the run folder), with the registries of every leaf's realm, no agent, no secret and no service: no build
  needs Postgres or S3, and a sandbox with services did not stop on the real engine. Odin runs each leaf's
  `release.sh` in the leaf with `OUT` set to an empty folder of the snapshot and no other variable, after writing
  the toolchain's versions (`go version`, `node --version`, each when the sandbox has it) to the log, then stops
  the sandbox, whether the release was made or not, so the grader never starts beside it. One sandbox builds
  every leaf's release, so a leaf's `release.sh` can write into another leaf's release folder: a known cost of
  sharing the sandbox, which the bounds and the file-type checks do not catch. The whole release has the
  grader's timeout (`grader.timeout`; 20 minutes with no grader section). Odin copies the release out itself, so
  every file of the export is the host user's, and gives the snapshot's folders back to the host user, so that a
  later export can empty them (B-139). A project with no acceptance realm, or a run with no sandbox, exports no
  release; when a leaf ships a `release.sh` all the same, `ygg run grade` and `ygg bridge` print
  `no release: the project has no acceptance realm …` (or `no release: the run has no sandbox …` for a run
  with no sandbox) to standard error, and the grade's `grade_started` event carries it as its note. The copy is
  bounded on its own: 128 MiB a file and 512 MiB in all, with no symlink, device or other special file, and no
  symlink on the path from the release's folder down to a leaf's (`.ygg`, `.ygg/release`, `repos`, …), which
  Odin checks before it makes a leaf's `OUT` and before it copies. A release that fails, times out or breaks a bound fails the export, which is left empty, and so
  the grade (`GradeFailed`). The build's output, and the failure after it, go to `release.log` (`0600`, at most 4
  MiB) beside `grade.log`. A release is kept in the run folder (`release/`) under the commits it was built from
  and the releaser's key (the acceptance realm, its version and hash, and its acceptance image), so a second
  export of the same commits by the same releaser does not build it again.
- Limits the grading container with `grader.memory` and `grader.cpus`. `grader.memory: none` and
  `grader.cpus: 0` ask for no limit, for an engine that cannot apply one; `ygg doctor` warns when either is
  set, because only the timeout then holds a suite that hangs. `ygg doctor` also finds the grader containers
  a killed `ygg` left (label `ygg.grader`) and removes the ones no live run holds.
- Serves the local models' list to the scripts (local-models spec §3.2 to §3.4): `ygg models preset FILE` prints
  llama-server's preset INI, `ygg models server FILE` prints NAME, NETWORK, PORT, HOST_PORT, WEIGHTS and STATE as
  `KEY=value` lines (`schema.ParseModels` checked every value, and the command refuses a WEIGHTS or STATE path
  that is not plain, `^/[A-Za-z0-9._/@+-]*$`, so a shell reads the lines unquoted; a symlink serves a path with
  spaces); with `--config FACTORY` it adds `ENGINE_WEIGHTS` and `ENGINE_STATE`, those two paths mapped through the
  factory's `sandbox.mounts` with `sandbox.Config.MapPath` (the Podman machine sees host files only through them),
  and refuses, with nothing on stdout, a factory with no sandbox section, a path no mount covers, or a mapped path
  that is not plain), `ygg models sources FILE` prints, for each model in sorted name order and each file of its `download` in the list's
  order, the line `<model> <repo> <revision or main> <path>` (a model with no `download` prints nothing; a bad list is
  refused with nothing on stdout), for the setup script to fetch; `ygg models image [--cuda-arch N]`
  prints the tag of the model server's image without building it (the tag `build` with the same value prints: another
  architecture gives another tag), and `ygg models build [--cuda-arch N]` builds the
  image (`Driver.BuildModels`) and prints the tag. The config names no model list: `ygg models` takes `--models`, or
  `models.yaml` of the config folder. A run knows the server only as an endpoint, and no sandbox joins its network. `ygg doctor` has no
  check of it: it asks an endpoint for its list. `ygg doctor --gpu` checks the GPU without a list too; a plain `ygg doctor` does so only
  where that file is.
- Knows a live run, or a live bump, by its lock file (`internal/lock`). Who takes a lock writes one line into the file,
  `<pid> <start>` and a line feed: its process id, and field 22 of that process's `/proc/<pid>/stat`. `lock.Take` and
  the clean's own `takeLock` do it through `lock.WriteHolder`. The entry stays after the release, so a reader
  (`lock.HeldOrUnknown`) compares it with the `FLOCK` lines of `/proc/locks`. The lock is held when a line has the
  file's device and inode, or when a line has its inode and the entry's process id, and that process started when the
  entry says (on btrfs the device numbers differ). With no such match, such as an entry that an earlier holder left or a
  lock that an older `ygg` took, `/proc/<pid>/fd` of each line with the inode tells. When that cannot be read, or the
  list cannot, the answer is "cannot tell". `run.Locked` hands on the three answers: held, not held, cannot tell.
  The kernel gives a long `/proc/locks` in pieces, and one reading can lack a held lock while others come and go. Only
  a list of at most 2048 bytes is sure. When a longer one shows no holder and the entry's process lives, that process's
  open files are looked at. The list is then read up to 20 times until it shows the lock. So for a long list "not held"
  still rests on odds for a lock that an older `ygg` took, with no entry of its own, and in the moment between the lock
  and the entry. A reader in another process id namespace does not see the lock of a process outside it, since the
  kernel leaves that line out: do not use `ygg run clean` in a container on a project whose runs are on the host.
  `lock.Take` refuses a lock file that is a link, or whose folder is one, since it writes into it.
- Says "cannot tell whether a ygg works on this run" when it cannot tell, and never that the run ended or runs.
  `ygg doctor` and `ygg view status` print the sentence for a run whose `run.json` says that it runs, and the like for
  an unfinished bump. The search for leftovers (`findLeftovers`) stops nothing of such a run or bump, and warns that it
  left it alone. `ygg run clean` refuses, and names the run or the project's runs lock; it names `/proc/locks` only when
  that list cannot be read. The renaming of a run refuses. The dashboard starts no answer and names the command that a
  person runs. `ygg run retry` refuses a run that is not done and names `ygg run resume`, which takes the lock itself
  and continues the run when the lock is free. It goes on with a run that is done: `run.OpenForRetry` takes the run's
  lock and the project's before it changes the run or a leaf, and refuses when another process holds one. A retry sends
  a kept tracker update, which writes `run.json`, only when it knows that the run's lock is free.
- Finds, in `ygg doctor`, the empty pods that compose leaves behind when a sandbox goes (named
  `pod_ygg<run id>...`, no label), reports their number and removes the ones no live run or bump holds. A
  pod is tied to its run by its name starting with the run's prefix, so a pod that matches no run of the
  project is left to `ygg doctor` in the project it belongs to. A pod that cannot be removed is a warning.
- Finds the networks of a sandbox that has no container any more (`findSandboxNetworks`), which a `ygg` that was killed
  while it stopped the sandbox leaves. They are tied to a run by the name of their compose project, as a pod is.
  `ygg doctor` names them, and `ygg run clean` and `ygg run rm` remove those that no live run or bump holds, never by force.
- Says, after a `ygg run resume` of a run that is done, that something may be left when a `ygg` ended before it had
  cleaned up, with the `ygg run clean` that shows it (`sayLeft`). It judges by the run's record and the socket folders and asks
  no engine, so it is silent when the kill came while the gateways of a run that is done were closed and no socket is left.
- Builds the routing indexes (spec §8) at a pointer move whose node lists them as generated files, in the
  project umbrella, with no model call: the wiring index (the block of `REPOS.md` between its two markers)
  and the impact index (`.ygg/impact.json`). Every edge is tagged `extracted` (read from a manifest, an
  import, an OpenAPI file or a lock file) or `inferred` (a guess). The generator reads a leaf with a bound on
  the bytes of a file and the number of entries, and never follows a symlink out of it. The impact index is
  read with a bound of 8 MiB, as a regular file and not a link, and it is written atomically (a temporary
  file, synced, then renamed), so a failed write leaves the old index whole. Each build writes
  `routing_index_built`.
  The indexes of a public umbrella add no name of anything private: they leave out each private repository, each project below that is private or cannot be
  read, and every edge to one. `left_out` in the impact index and the ledger line say how many, with no name.
  The `go.mod` or `package.json` of a public leaf can name a private one all the same: everybody reads that already, and an index does not take it out.
  In such an umbrella the first pointer move after the update of `ygg` that brought this makes smaller indexes, and it can stop once at each of two places. The shrink
  guard stops when fewer than half of the rows are left: approve it when what is gone is private. The bench fails the node when its questions ask for a private
  repository: take these out of `.ygg/routing-bench.yaml` and commit that before the run. If the node failed already, do it in the project that the run works in, and resume.
- Guards the generated files with the shrink guard: a pointer move is refused, at the hard approval point
  `shrink-guard`, when a generated file keeps fewer than half of the rows of its last version. It counts the rows of the tree that is committed.
- Reads each name under `generated:` as the literal path of one file. The move builds the tree of its commit in an index of
  its own, asks the guard about every path in which that tree differs from the project, before the checks and after them, and commits that tree.
  A name that is a folder, or a file that nobody made, fails the move. Where the project's last commit has a folder of that name and nothing is there now,
  the move takes its files away, and the guard sees each of them. The folder of a publication and the files of a new repository are
  literal paths too.
- Measures an index before it ships. A pack's `routing: {threshold, bench}` block makes the indexes ship only
  when they answer at least `threshold` of the questions of the project's bench right
  (`.ygg/routing-bench.yaml` by default); an index under the bar, or a bench that cannot be read, fails the
  node and writes nothing. A pack with no block ships its indexes unmeasured.
- Judges a pointer move that changes a contract (the `pointer-contract` gate). It compares the commit the
  project points at with the leaf's `main`, against the impact index of the last shipped version. A change is
  judged by `extracted` edges or by `oasdiff`. A guess alone never passes: the verdict is `escalate`, and a
  person decides in every mode. So does a change of a contract that nobody is known to read, when the index left repositories out: one of
  them may read it. A contract that the index lacks is found by its name in the leaf, at the commit the project points at, and its folder is watched too, but not when it is in a folder
  that the index does not read (`testdata`, `vendor`, `node_modules`, `dist`, `.factory`). The folders of every other such file stay watched with all below them, their `testdata` too:
  the leaf was private when the index was made, or is now, or was listed later. A shipped index that is over 8 MiB or cannot be read also gives `escalate`,
  and so does a move that changes too many contract files. The commit it judged is recorded in `run.json`,
  and the pointer move refuses any other commit. The ledger line is `pointer_contract_checked`.
- Decides whether a contract change that a leaf reads (the verdict `fail`) is in the approved spec (spec §3.4,
  §7.1). It is only when all of these hold: the gate is in a task and that task has contract text; every
  operation, a path with a method, that the move adds to a contract file is in that text; the move removes no
  operation; and `oasdiff` reports no breaking change. The gate then passes by itself in key-points and
  unattended mode, and its gate file and the ledger line name the operations and the task. Every doubt says
  no, and the gate stops as before: a file or a text that is not OpenAPI, a contract that is new or deleted in
  the move, a symlink, a host with no `oasdiff`, an `oasdiff` that fails. Paths are compared as they are
  written, methods in small letters only, and a path item that is a reference is not read. The verdict
  `escalate` is asked only when its one reason is that the index left repositories out: the approved spec holds the addition, whoever reads the contract. It must add an operation: a change that adds none stays with a person. No contract text opens another escalation. The fields of an operation are not compared here; the
  spec-compliance reviewer and the leaf's `contract` check do that.
- Bumps a dependency with `ygg project deps bump <package> <version> --canary <leaf> [--rollout <leaf>]...`. It
  refuses a leaf whose manifest or lock file has uncommitted changes, so that git is the way back. The
  canary takes the bump first and runs its `deps` and `unit` checks. Each product gets a `deps_bump` line
  with the note `started` before the tool runs, and a second line with the verdict. A product fails when the
  tool or the checks change a file that is not the manifest or its lock file, or when the manifest or the lock
  file differs after the checks from what the `deps` check judged. A product that fails is put back as it was,
  the rollout products after it are never touched, and the verdict is `fail`. A bump has its own folder
  under `.factory/deps/`, takes the runs lock of the project, and leaves the change uncommitted in the
  working copies. It runs in the sandbox of `factory.yaml`. With no `sandbox:` section it refuses (exit 2,
  before the lock) unless `--host` is given; the bump then runs on the host, and the first line of its ledger
  is a `deps_bump` line with no verdict whose note says it ran on the host. With a sandbox section `--host` has no effect. A bump that is
  cancelled, or whose sandbox does not start, ends its ledger with a `fail` line, so that `doctor` and
  `status` do not list it as unfinished.
- Walks the instance tree and moves pointers. It is the only writer of umbrellas, `features.json`,
  the ledger, gate files and reports (spec §3.3).
- Does every git operation, from the host (spec §6.3).
- Writes the hash-chained ledger and serves the `ygg` CLI.
- Holds routing (spec §8) and observability (spec §10) as packages.

### Credentials

- One holder serves the credentials of a `ygg` process (`internal/credentials`): each endpoint's, by the endpoint's
  name, and each tracker's token. An endpoint's `credential` names a command or a variable (`env`). Without one,
  `claude` and `openrouter` read their usual variables, `CLAUDE_CODE_OAUTH_TOKEN` and `OPENROUTER_API_KEY`, and an endpoint
  of the operator's own needs no credential. For a credential whose config names a command, it runs the program with its arguments and no
  shell, with the environment of `ygg` less every credential variable (the two usual
  ones, each `credential.env`, each tracker's `token_env`, and `YGG_TRACKER_TOKEN`), its standard error on the standard error of `ygg`, and reads
  the credential from its standard output, less one trailing line end. It runs the command at the first need and at
  most once in the life of the process. The command runs under no caller's context: a caller that is cancelled stops
  waiting, and the command goes on and answers the others. For a credential with no command it reads its environment variable.
- Every program that `ygg` starts on the host gets an environment without `CLAUDE_CODE_OAUTH_TOKEN`,
  `OPENROUTER_API_KEY`, `YGG_TRACKER_TOKEN` and each variable that an endpoint's `credential.env` or a tracker's `token_env` names. The program keeps the
  environment it was started with for the holder and for `report --redact`, and takes those variables out of its own:
  the three fixed names before it starts anything, any other name as soon as `ygg` reads a config that names it.
  The names come from the file's bytes, so a config that does not load gives them too (`ygg doctor` still starts an
  engine from one), and so does the work folder's config that `ygg models` reads for itself. A config that loads gives
  them from its parsed form as well, so that no spelling the loader takes is missed. The host's checks, `oasdiff`, the
  tracker's adapter and the sandbox's engine calls get only the variables each names for itself.
- The accepted limit: a command that reads no config cannot know the names that a config gives, so its children keep
  those variables; the three fixed names are always removed. Such are `ygg init`, `ygg project sync`,
  `ygg library pin`, `ygg layers check` and `ygg layers show`, whose git reads a layer with it, `ygg run rm --no-containers`, and
  `ygg dashboard serve` until it has loaded a run's config.
- A `token_env`, and an endpoint's `credential.env`, must look like the name of a secret, since `ygg` takes it out of its own environment: its name holds
  `TOKEN`, `KEY`, `SECRET`, `PASSWORD` or `CREDENTIAL`, or ends in `_PAT`, in any letter case (the rule by which a
  report takes a variable for a secret). Any other, such as `PATH`, `HOME` or `XDG_STATE_HOME`, is never taken out,
  and the config is refused: `<file>: trackers: project "<name>": token_env does not look like the name of a
  secret, and is not shown, since it may be a pasted token: such a name holds TOKEN, KEY, SECRET, PASSWORD or
  CREDENTIAL, or ends in _PAT`. No message shows a value that may be the credential itself, pasted where its variable or
  its command belongs: a variable that is not set and has lower case letters, or the program of a command when there is
  no such program. The message names the key of the config and says why the value is missing.
- No agent and no model can print the credential of an endpoint, whatever its kind (change model-endpoints, R1). From its source it goes to
  the memory of `ygg`, through a pipe to the memory of the gateway of that endpoint, and nowhere else: no session, no
  adapter and no sandbox gets it. A `ygg` that the
  dashboard or the graph editor starts gets the environment the server was started with, so that it works when
  the source is the environment. The adapter of the tracker is handed its token as `YGG_TRACKER_TOKEN`.
- The environment is the weakest source: the system still shows the environment a process was started with, in
  `/proc/<pid>/environ`, to every process of the same user for as long as `ygg` lives, whatever `ygg` takes out of it
  afterwards. A command in the config leaves no credential there.
- The tracker config takes its token from the holder, whether the entry names `token.command` or `token_env`.
- `ygg run report --redact` hides the address of each endpoint of the run's config and of the one that `--config` names: the
  url, the host with its port and the host alone, wherever it stands, also in what a session that succeeded said. A host with no
  dot is often a common word, or the name of the endpoint or of a step: it is hidden in a url, with its port, and where an error
  names it as a host, and stays elsewhere. Of what
  `ygg` prints of a look-up it hides the host and each IP address, and that IP address in the rest of the report too. The
  loopback addresses stay when they have no port of an endpoint (`report_addresses.go`).
- `ygg run report --redact` also hides the path of a model's file, by which a server calls a model that got no name: each own
  name of a model in the ledger's lines, in `run.json` and in the configs that is a path, wherever the report has it.
- `ygg run report --redact` hides every credential the config names: each command's answer, which it asks for, and
  each credential variable that is set. It hides each as written, without the white space around it, line by line
  (lines of eight characters or more) and as a JSON string writes it. It reads each config the run
  used, and the one `--config` gives when that is another. A report that cannot learn what to hide is not
  written: a command of the current config that fails, or a current config that does not load, refuses it. An earlier config
  that is gone, that does not load, that changed inside a project or whose command fails is passed over with a warning; the current one outside every project, when it is gone, only
  when `--config` gives one.
- A command that deals with several configs (`report --redact --config`, `ygg run rm` over runs) has one holder take
  them all before it asks for a credential of any, so no credential's command is given a variable that another of
  them names for a token.
- An answer the command has given is returned to every later caller, one whose own context has ended too. When `ygg`
  ends, a command that still runs is killed, with the processes below it, and waited for: no command outlives `ygg`.
- `ygg run`, and each command that takes a run up again (`resume`, `retry`, `approve`, `reject`), refuses before it
  starts a session or records anything when a credential it needs fails: its command fails, or it has no source (the
  config names no command for it and its variable is not set). It asks for the credentials of the endpoints that
  serve the steps of the run's graph (`Setup.Endpoints`), on a resume too, and, for a run of a tracker item only, for the token of the run's project, by its
  `token.command` or its `token_env`. An endpoint that serves no step of the graph, and the
  tracker's token of a run with no item are not asked for, and neither does opening a run to run no session (an
  export, or a run that is done) ask for any. A resume takes the source that the config names then.
- That check looks first at every variable, which costs nothing, and only then runs the commands, once each. The
  refusal of a credential with no source reads `endpoints.claude.credential: CLAUDE_CODE_OAUTH_TOKEN is not set: name a
  command under endpoints.claude.credential, or set the variable`, and for a tracker `trackers.<project>.token: <NAME> is not set: name
  a command under trackers.<project>.token, or set the variable`. The name of a
  variable that is not set is shown only when it has no lower case letter, since a token may be pasted in its place
  (`credentials.Shown`). A credential's variable that is empty is not set; a
  `token_env` variable that is set and empty passes, since the adapter is handed it as it is.
- A run that is refused this way is left as it was: nothing is written to its files and no kept tracker update is sent
  before the check, a refused approval or rejection is not recorded, and the same command can be given again once the
  credential has a source. `ygg run --item` reads the item from the tracker after every variable has been looked at,
  and before any role's command runs; a `token.command` of the tracker runs for that reading.
- A command that exits with a failure, prints nothing, prints more than 64 KiB or does not end within five minutes
  fails the `ygg` command that needed it. The message names the credential and the program and never holds the
  command's output: `endpoints.claude.credential: the command op failed: exit status 1`. When `ygg` has no terminal on its
  standard input the message adds that the secret tool may need to be unlocked first.
- `ygg` refuses a config with `endpoints`, or in which a tracker's `token` names a command, when the config file, or any
  link followed to it (a file's or a folder's), lies inside a git work tree: a folder that holds `.git`, or any folder
  below one. Such a file could name a program that `ygg` starts, or the server that prompts and a credential go to, and
  a link that can be edited would choose the file. The message:
  `<file>: endpoints or a credential's command may only be named in a config outside every repository: move the file out of the
  repository, and name it with --config`.
- `ygg` resolves the config's path once and reads the file it checked. A config on a path it cannot resolve but can
  read, such as a pipe, is taken only when it has no `endpoints` and names no command. The message:
  `<file>: endpoints or a credential's command may only be named in a config file whose place can be checked`.
- Both refusals come when the config is loaded, before any command or session runs.
- `ygg` refuses an endpoint's `url` that no gateway can serve when it reads the config for a run: an `https` address of this machine,
  and an IPv6 address. With `privacy: strict`, a run whose graph uses a role at an endpoint of the operator's own needs
  `private: true` there, and an address that is `https` or on this machine (`run.checkPrivacy`).
- `ygg endpoint models <name>` (`internal/cli/endpoint.go`) prints entries for the config from an endpoint's own list. `internal/endpoint`
  asks: `GET <url>/models` with no credential and no proxy, over IPv4, no redirect followed, 16 MiB and 10 seconds at most. No message holds the
  address or a text of the answer. The context is `meta.n_ctx`, else vLLM's `max_model_len`, else the smaller of `context_length` and the `--ctx-size` among the
  arguments that the list reports, which `--parallel` divides unless `--kv-unified` is there. A `context_length` alone may be the most that the weights allow, so the context is then missing. At `openrouter`
  it is the smaller of `context_length` and that of `top_provider`. `off` is an effort only where the list has `none` and the model
  does not always reason. A model that the config's own reader (`schema.ParseFactory`) or a run (`run.CheckSentName`) would refuse gets no
  entry, with the reason. The first 2,000 models of a list are taken. An address of this machine or of its network may be asked, since a person
  asks by hand; a link-local one may not. A run refuses a name that leads to this machine (`internal/gateway`), so this command and `ygg doctor`
  then say so in a line, which shows no address.
- A config from before endpoints, with `credentials`, `models` or a role's `price` or `images`, starts nothing: it is refused
  with the lines that take their place. `ygg doctor` prints the refusal of a config over several lines, as `ygg run` does: with the line breaks
  of the refusal, and none that a word of the config or its path holds (`refusal` in `internal/cli/doctor.go`). What only reads or cleans a run still takes it (`credentials.LoadOld`), less those keys:
  `ygg view status`, `ygg run rm`, `ygg run clean`, the dashboard's clean-up and the metrics. A tracker's token is asked for
  as ever, so `ygg run rm` tells the tracker of such a run too, and a `token.command` keeps the rule above. `ygg run report --redact`
  refuses a run whose current config is such a one, since it cannot ask for the credentials that the report must hide.
  It also refuses a run that was started before endpoints, whatever its config is now and also when this `ygg` took it up
  again: the records can hold what only the old config named. `run.json` says it: only a start writes `since_endpoints`. A run
  whose `run.json` cannot be read is refused too.
- `ygg doctor` names the source of the credential of each endpoint that serves a role, and of each tracker entry,
  and runs no credential's command: `endpoints.claude.credential: from the command op` or `endpoints.claude.credential: from the
  environment (CLAUDE_CODE_OAUTH_TOKEN), the weakest source`, with a warning when that variable is not set. A tracker's
  line is `trackers.<project>.token`. It prints the program alone, never an argument or a value.
- `ygg doctor` asks each endpoint of the config for its list of models, as `ygg endpoint models` does, with no credential and at no cost
  (`internal/cli/doctor_endpoints.go`). It warns when a `context` is above what the server runs with, when the price of an OpenRouter model
  differs from the public list or its `efforts` have `off` while the model always reasons, when an endpoint of the operator's own on another machine has a credential and says `paid: false`, and when
  its `url` there is `http`. A `SKIP` line says what it could not check: all of `claude`, which gives no list without a credential, and a
  context that the list does not name. It speaks of a model whose name at the operator's own server looks like the path of a file, by the rule with which a redacted report hides such a name (`pathOfModel`: a name with more than one slash is taken for a path too), since the ledger and
  the views of a run show that name, and never prints the path. That is a warning, and an `OK` line for a name with nothing of a path but its slashes, which can be the server's own (`clearlyPath`). A server that wants a credential, and whose entry names none, is a warning. An endpoint that does not answer is a warning, never an error.
- What `ygg doctor` says of credentials, places, adapters and the gateway's image goes by the choices of `roles`, of `replace` and of the
  library graphs that the config names in `default_graph`, `params` or `replace`. Of those graphs and of the packs in `graphs.dir` it prints the
  remarks of the run's own table (`run.LookAt`), such as a step that may get pictures and whose model reads none, or why a
  run would be refused. The pins of the project are asked first, by the functions of a run (`run.GraphOfLibrary`, `run.CheckPackPin`). It says that it looks at no
  other graph of a library, and names a library that the config lacks. A choice that each of its endpoints would refuse (`run.CheckServed`) is an error, such as at one that is not private in a strict config.
- An endpoint's own name for a model (`as`) is the operator's. No refusal, remark or line of doctor holds it, but the key of its entry: they
  can end in a redacted report. The table of `ygg run --dry-run` shows it.

## A run that waits

How an answer reaches a process that stays at a run's stop (change a-run-that-waits, part B). `internal/waiter` holds the
loop and the mailbox, `internal/cli/waiting.go` what a command does with them, and `internal/cli/detach.go` how the
process comes to stay.

- **Who waits.** `ygg run`, `resume`, `approve`, `reject` and `retry` leave a process that stays when their standard input
  is a terminal or they have `--wait`. With `--no-wait` or `--wait=false`, or a config whose `wait` is 0, they leave
  none; `--wait` with such a config says that it has no effect. `ygg bridge` and the dashboard give their commands no
  terminal, so they start none. Once a process waits, it waits at each later stop, until its time, `ygg run stop` or an
  answer with `--no-wait`, also when that answer comes from a command with no terminal. A refused answer ends nothing. A
  command that takes the place of a waiting process leaves a new one, unless it has `--no-wait`.
- **Which credentials it has.** Those of the places that the run recorded. It runs no command for an answer. An answer whose
  config needs another credential for a step with work left (`Setup.EndpointsWith`), or leaves a step without its place, goes
  back to its sender, which runs it or refuses it (`Holder.CanGive`). A credential that only done steps need sends none back.
- **What shows it.** Once its wait began, and again at each new stop, the output says until when `ygg` waits and the command
  that ends the wait. `ygg view status` and the run page say so too. The run stays `stopped`.
- **The decisions file** of `--decisions` is read once, by the command that was given it. The process that acts on the
  answer gets the bytes that were checked, over the socket or in the posted answer, and does not open the file again.
- **A config by number.** A sender refuses `--config` with a path under `/dev/fd` or `/proc/self/fd`, or `/dev/stdin`: in
  the waiting process the number names another file.

- **Two processes.** A command that is to stay for its run starts `ygg` again: the first process follows the second one,
  which runs the command. The first marks itself as not dumpable, with a soft core limit of 0, before it makes a pipe;
  the second does so before it says anything. Where a process cannot be marked, no run is waited for, and `ygg` says so to a command
  with `--wait`.
  A command that takes a run over does the same.
- **A socket and two pipes** are the second process's files 3, 4 and 5, which no program that it starts gets, and it
  keeps no other file that the caller had open, but one that an argument names under `/dev/fd` or `/proc/self/fd`, as a
  shell's `<(command)` does. It closes such a file when it leaves the terminal, so it holds neither the file nor a lock
  on it through a wait. It moves the two pipes to numbers from 100 up, so that an argument that names a file which the
  caller did not open names none of them. Over the socket the values of the environment go to the second process,
  which was started with a marker variable and `TZ` alone, so no value is in an argument, a file or a first environment.
  Another program of the user could open a pipe through `/proc` before the second process is marked, not a socket, and
  the second process takes the socket only when the process that started it made it (on Linux; elsewhere no run waits).
  It closes the socket before any credential's command runs. On the first pipe it says where it is: marked, gone from the
  terminal with the names of its two files, and its exit code. On the second the first process says what it has done and
  what to stop. A second process whose first one ends before it gave the values ends with an error, and so does `ygg`
  started with the marker and not by `ygg`.
- **Leaving the terminal.** The credentials' commands run in the second process while it has the caller's standard
  streams and terminal. Once the run is open it makes `answer-<id>.out` and `.err` in the run's folder, seals its holder,
  starts a session of its own, puts the null device in the place of the three streams and moves to `/`, so the paths of
  the command are made absolute before. The graph reference stays as it was given, and a relative `YGG_HOME` or
  `XDG_STATE_HOME` too, so each is taken as in one process. A closed terminal does not reach it, and the programs that it
  starts hear a hangup as before. What one of the two files cannot take, on a full disk, goes to the first process over
  the pipe.
- **Following.** The first process copies the two files until the second one gives the exit code, which it does after
  the run is closed, once the wait began or with why it did not. The second one removes nothing before the first has the files open. So a caller
  reads to the end and finds no lock held. Killing or hanging up the first process leaves the second one at work.
- **Signals.** `SIGINT` and `SIGTERM` to the first process or to a sender stop a run that works, as they stop any
  command: the run is interrupted, and a resume starts its node again. They end no wait. The first process says it on the
  pipe, so also when the second one already left the terminal's group. A sender whose answer is being worked on writes
  `stop-<id>.json`, which the waiting process takes by the rules of the answer, and follows on to the result. A second
  `SIGINT` or `SIGTERM` lets either of them go when the process does not react, and says that it may still be at work.
  A first process that was told to stop before it listened starts no second one. `SIGHUP` ends the first process or the
  sender alone. `SIGINT` or `SIGTERM` to the waiting process itself ends the work in hand and the wait, and with it the
  credentials that the process holds. After an answer that a sender stopped, the process goes on waiting only when the
  answer left the run at its stop.
- **`ygg run stop <run-id>`** ends the process that stays for a run. It writes `halt.json` in the run's folder, which
  that process looks for from the moment it leaves the terminal, so also before it first waits. The request stops work as
  `SIGINT` does and ends the wait. The command returns when `waiter.lock` and `work.lock` are free, and says after 10
  seconds that the process has not ended: that it is still ending its work, or that it does not react. Where it stopped
  work before the run reached a stop, it says so and names `ygg run resume`. When no such process is there, it says so,
  or names the process that holds the run's lock; it stops no other command.
- **A killed waiting process.** Its sender says that the answer was not taken when it had not taken it, and else that it
  may have been taken. It never sends again.
- **A lock that is released** by a process that is not dumpable loses its holder's entry. No other program can look at
  the open files of such a process, so a reader of a long list of locks could not tell whether it still holds the lock.

- **One waiting process for a run.** It holds `waiter.lock` in the run's folder, and writes until when it waits into
  `waiter.json`, which counts only while the lock is held. The time is over by the wall clock,
  which counts the time a machine slept, or by the clock that is never set, whichever says it first. It begins anew at
  each stop that its own work reaches. A time of 0 begins no wait.
- **An answer** is `answer.json`, mode 0600: the verb, the gate, the code, the texts and flags, the sender's build. It
  holds no credential. The sender posts it under `mailbox.lock`, and a second one is refused while one is pending. The
  waiting process takes only a regular file of its user that no other can write, at most 512 KiB, through no link,
  under the same lock; it makes the two files for what the answer prints, and only then removes it. It holds `work.lock`
  until it wrote the result. What else stands at `answer.json` is named to the sender and stays. `waiter.json` and a
  result are read by the same rules.
- **The sender** copies what the answer prints (`answer-<id>.out` and `.err`) and reads `result-<id>.json`: an exit
  code, or that it has to take the run over. When no result can come it says that the answer was not taken, and
  withdraws it, or that it may have been taken. A sender that is cancelled withdraws a pending answer, and hears the
  result of one that has ended; what it does with one that is being worked on is under **Signals**. It never sends again by itself, and makes no file in the run's folder but its answer:
  it takes `mailbox.lock` only when the file is there (`lock.TakeThere`).
- **It ends** at the time, after an answer with `--no-wait` that was not refused, when the stop or the run is gone (`run.json`), when `waiter.lock` is gone, so that nothing could reach the process, or
  when a takeover asks. A takeover holds
  `mailbox.lock` from its check of the run until the process is gone, and asks with `end.json`, which the process sees
  without that lock. It is refused while an answer is worked on. A pending answer stays untaken. A wait takes
  `mailbox.lock` before `waiter.lock`, so that the two never wait for each other. With no stop and no answer pending it
  ends without the mailbox, since taking a lock makes its file again in a folder that `ygg run rm` removes.
- **What cannot be written**, as on a full disk, ends no wait: an answer whose files can't be made stays pending, and a
  sender whose result can't be written is told that the answer may have been taken.
- **The mailbox is no proof** of who answers: any program of the user can write it.
- **Credentials.** `Holder.Seal` and `Holder.Settle` leave no credential's command running or able to start, and
  `Holder.CanGive` says whether a config can be served without one.
- **Staying.** A command stays after it left the run at a stop: it returned, so the run is closed and no lock of the run
  or the project is held. It seals its holder, and keeps of the run only its id, its place, its setup, from which it tells which endpoints serve its steps with the config of an answer,
  whose tracker's token it needs and the time. It waits `wait` of the config that the run used last, 12 hours when the
  config says nothing.
- **Each answer** runs as a command of its own with the same holder and no config learned, so every config is read anew.
  It reads the config that the answer goes on with once, asks `CanGive` about those bytes, and every later read gets
  them or is refused. The answer keeps that parsed config and the key of the project's tracker entry, both taken once, and
  uses them for the tracker to the end: the file may be edited, and the project's `origin` changed, while the run works.
  Without a wait the tracker's config is read afresh. A posted path that is not whole is refused. When the holder cannot
  give what the config needs, or the sender is another build (the SHA-256 of
  `/proc/self/exe`; a file that cannot be read counts as another), it gives the run back. A refused answer changes the
  run no more than a refused command does, and the process goes on waiting.
- **Taking a run over** is one path, for a sender that the run was given back to, for `resume` and for `retry`: get the
  run's credentials with no lock held, take the mailbox, check that the run stands where it did, end the process. A
  command that cannot get them says so, and the process goes on waiting. It waits a few seconds for an answer that is
  being worked on, before any credential's command runs, and is then refused. A `retry` of a task that the run cannot
  take up again is refused before that. A takeover whose process does not end says so once; one that is stopped then says
  that the process may have ended. A sender whose answer is still pending after a few seconds says, once, why
  that can be, and that Ctrl-C takes it back. The command that took over answers for the
  wait from then on, and stays also when it then refuses what it was asked for.

## Gateway

The package `internal/gateway` runs the gateways of a run (changes credential-gateway-claude-code and model-endpoints,
R23): containers of Gleipnir's `gateway`, each of which holds the credential of one endpoint outside the sandboxes. A run
has one for each endpoint that serves a step of its graph, and none for an endpoint that is only in the config. A session
gets the address of its endpoint's gateway and a placeholder that this one alone knows, never the credential, and its
sandbox opens no host of a provider.

- **Who gets which.** The sandboxes that can hold a session: a leaf's, a reviewer's and a scratch one. Each is told the
  gateways of the steps whose sessions it can hold, and no other: a leaf's those of the steps that work in the leaf, a
  task's among them, a reviewer's those of that reviewer. A snapshot and a drawing get none.
- **The names.** A sandbox reaches the gateway of the endpoint `rack` as `ygg-gateway-rack`. No service may have a name
  that begins with `ygg-gateway`.
- **Refused before a session starts,** and before the credential's command runs: a role whose model the gateway's lists
  lack (the message names the role, the known models and what to change in `factory.yaml`), a realm that opens
  the host of an endpoint to a sandbox, a service with the name of such a host or of a gateway, no sandbox section, a
  runtime folder that cannot hold the socket to a server on this machine, and an engine without the gateway's image (the
  message names `ygg sandbox build`). `ygg doctor` reports each role with a model that the lists lack. A paused run goes
  on after the model is changed in `factory.yaml`, since a resume takes a changed config.
  The hosts are those of `claude`, of `openrouter` and of every endpoint of the config, also of one that serves no step, at
  any port, for each realm of the run and the services of each umbrella. A message names the operator's own server as
  `endpoints.<name>`, never by its address, and says that the endpoint can go from the config too. `ygg doctor` warns of such a realm, and of one with such a service, in `realms.dir`, and of a runtime folder that
  cannot hold the socket, for each endpoint that could serve a role, and `ygg run --dry-run` refuses both. It is the name that is compared: another name of the same machine is not seen.

- **For each `ygg` that works on the run, and only when a step needs one.** Without such a step nothing is looked up and
  the engine is not asked. `gateway.Open` opens all of them in one call, before the first sandbox that can hold a
  session: the credentials and the addresses of all are there before anything is made, and one that cannot be started
  ends the others too, unless only done steps use it. Two endpoints at one server have two gateways.
- **Before the engine**, a run id that is none is refused: an empty one would match the gateway of every run.
- **Before a token**, `ygg` sets its own core limit to 0, which what it starts afterwards inherits, and removes what a
  killed `ygg` left of the run: the containers with the label `dev.ouroboric.ygg.gateway` and the run's id, then the
  networks with it. Nothing is removed by force. A container that has ended is removed at once. Any other is waited for
  10 seconds, since a gateway whose `ygg` is dead ends by itself after 8, and one that never ran, which a client killed
  during the start leaves, may be another `ygg`'s that is starting. After that one that never ran is removed. One that
  runs or is paused belongs, it may be, to another `ygg`, such as one in a copy of the project, whose lock is another
  file: the run is refused, with the container's name, its state and `podman rm -f NAME` for when there is none. A
  network that a sandbox is still on stops the run with a message that names `ygg doctor` and `ygg run clean`, so `ygg`
  opens the gateway after it stopped the sandboxes that the run recorded. A token with fewer than 20 characters, or with
  a space or a character that is not printable ASCII, stops the run with a message that names the endpoint. A
  credential's command runs once, and its answer goes to the standard input of the endpoint's own gateway.
- **The endpoint** of a gateway is one of the config (`gateway.Endpoint`: its name, its `url`,
  the socket for a server on this machine, and what gives its credential, or nothing). A `url` that no gateway serves, a
  server on this machine without a socket, and `claude` or `openrouter` without a credential are refused before the
  credential's command runs.
- **An endpoint that only done steps use** (change model-endpoints) never refuses, stops or fails a run, but for a realm that
  opens the host of an endpoint of the config: that is refused at every start and resume, whatever is left to do. Its gateway is
  there for a rejection that sends the work back. When the choice of the run (`--serve`, a run file, `serve`) does not
  name it, it is not opened, and its credential is not asked for. Else it is opened as the others are. When its credential
  cannot be had, when its gateway does not start, or when the gateway is given up later, `ygg` says so once and the run
  goes on. It does not say so of an endpoint whose step has work again by then. A process that waits opens it only when the
  config of the answer has it as it was, since the credential was asked for that server. When work goes back to such a step
  while its endpoint is not open, the run stops before the session, with exit code 1 and no attempt spent. The message
  names the step, the endpoint and the `ygg run resume` that opens it. The
  record keeps the place of a done step. A done step whose endpoint is no longer in the config is still refused.
- **The addresses.** `ygg` looks up the name of the endpoint, `api.anthropic.com` for `claude`, on the host and takes the IPv4 addresses alone, and again every
  five minutes. A first look-up that gives none stops the run. A later one keeps those of before.
- **An address that is refused** (`address.go`; change model-endpoints, R14). At each look-up `ygg` refuses an address
  of this machine (`127.0.0.0/8`, `0.0.0.0/8`, `::1`, `::`, what its interfaces have at that moment, and what the kernel
  takes as its own by a route), a link-local one, one in a network of the container engine, the run's own among them,
  and one that is no single machine's (multicast, broadcast and reserved). An IPv6 address counts too, and so does an
  IPv4 address inside one (mapped, compatible, translated, NAT64 and 6to4). One such address refuses them all. Only a
  link-local IPv6 address beside an IPv4 one is passed over: a machine of a home network can have both, and no gateway
  dials IPv6. The gateway itself judges no address, so this is the only place. The first look-up comes before the run's
  network is made, so its addresses are judged again after that. A first refusal stops the run. A later one is shown
  once in the terminal, and the gateway keeps the addresses of before. When the interfaces or the engine's networks
  cannot be read, or the kernel answers the question for a route with anything but "none", the look-up has failed. A network of the engine that hangs on the operator's own (`macvlan`, `ipvlan`,
  or a bridge with `mode=unmanaged`) is left out. For any other the message says to publish the server's port and to use
  it with `localhost`; at `claude` and `openrouter`, whose names never lead to one, it says to look at the resolver of
  this machine. An address of 100.64.0.0/10 passes, since home networks with Tailscale use it. `localhost` and
  `127.0.0.1` in an endpoint's `url` mean the socket and are not looked up. Any other name or address of this machine is
  refused.
- **What a run keeps of a look-up that failed** names the endpoint as the config does, and says why. The host, the
  address and the resolver's words are on the terminal alone, since no record of a run holds an address of an endpoint.
- **The network** `ygg-gw-<run>` is one for all gateways of the run, is internal and has no IPv6. `ygg` asks the engine
  about it before each gateway starts, and again once that one is ready, before a sandbox joins it: it then holds the
  run's gateways alone, among containers in every state. Anything else stops the run. A look waits for a start that is
  under way, since the engine can show a container before `ygg` has its name. The last gateway that ends removes the
  network.
- **Feeding.** The first line on the gateway's standard input is the endpoint: its kind, its credential or `null`,
  whether the run is strict, and for a server of the operator's own its address, or the path that it has behind the
  socket. Then come the addresses, which an endpoint with a socket has none of, and a beat every second. Each `begin`
  names the session's program (`agent.Spec.Program`) and its models, one alone but at `claude`. Each try of
  a session has a name and a placeholder of 128 random bits of its own. It starts after the gateway said `begun` for it,
  and `ygg` sends `end` when it is over. The report `ended` is waited for 10 seconds, and 20 seconds for a session that
  had a 401. A line that `ygg` does not know, or one that it cannot read, ends the gateway.
- **Memory and sessions.** The gateway's container gets 128 MiB, and 128 MiB more for each session that the graph may
  run at once. No more than that number are live at the gateway: one more waits until one has ended.
- **Nothing blocks for ever.** A write that the gateway does not take for 10 seconds closes its input, and the gateway's
  end says that it took none. A `begun` is
  waited for 30 seconds. A session with no model, with several where one is allowed, or of a program that the endpoint
  does not serve is not begun, since the gateway would end for every session.
- **What the reports say more** at an endpoint that is not `claude`: the size of a request, and the tokens and the cost
  that the endpoint gave. Each is `null` when it is unknown, and never 0 for that. An answer with no size was never sent
  and cost nothing. `Report.Sent` has each request of the session that was sent, also from before a restart and when no
  report of the gateway came. Past 200 they are added up, by their status and by what is known of them, so none is lost.
  `Report.Confirms` has the gateway's own requests after a 401. Their line names no session, so the first session that
  finishes at that gateway after one has it, and no other. A cut that was sent is a last answer too.
  `Report.Restarted` says that the gateway ended while the session ran, so a request may be missing from these. A line
  `signed-reasoning` says that an answer held reasoning which the program would not send back (`Report.Signed`), and
  that session ends at once (`Session.Signed`).
- **The small request** (`Gateway.Small`; change model-endpoints, R20) is one of the gateway's own, for a program, a model and
  an effort; `off` goes as `none`. `ygg` asks a gateway for one at a time and waits six minutes, since the gateway gives it
  five. A small request that the gateway sent by itself after a 401 is not the answer to it. A gateway that ends meanwhile
  is started again and asked again. `Small.Lost` counts what was asked and had no answer, also beside an error, since it may
  have cost something.
- **Before the first session** of each `ygg` that works on a run, it asks for one small request for each model, endpoint,
  program and effort of the steps that are left (R24; `internal/engine/small.go`): those to one endpoint one after the
  other, the endpoints side by side. A step whose `when` the run already knows to be false, such as the UI design once
  the spec names no UI leaf, is not asked for. A 5xx and a connection that broke, before the answer or in it, are asked
  again as often as a session is and with the same waits, and each try's cost counts. A server that used up the gateway's
  five minutes is not asked again. The first that fails ends the wait for the others, and no session starts. A 402, or
  a 429 that is still there after five minutes, pauses the run (exit code 4). Anything else stops it (exit code 1) and
  spends no attempt. The message names the endpoint, the model, the effort, the steps and the status, and what may help:
  another effort for a 400 or a 500, the model's name for a 404, the credential for a 401, and for no answer or a 503
  of a server of the operator's own that the model may have to be loaded first. After another 5xx it says to try again
  later, and after a 200 that was no whole answer that the `url` of such a server may be wrong. An error inside an answer is judged by
  its code. An interrupt ends the wait at once, and the gateway drops its request when it ends with the run. After 15
  seconds the terminal says what `ygg` waits for.
- **The engine's client** runs in a process group of its own, so an interrupt of the terminal does not end a removal.
- **A gateway that ends** while its `ygg` lives is started again alone, and the sessions at the others go on. It comes
  back at the same address, so the firewall's rules stay right. Its first lines are the endpoint, its addresses and a
  `begin` for each live session, and only then a beat, since it listens at the first beat. `ygg` keeps the token in its
  memory for this, so the credential's command runs once. A session that begins while it is down waits for it. A session
  that ends then has no report. Each restart is one line in the terminal and in the log. A session that ran on the
  gateway has met its end unless an answer of it follows.
- **A start that fails** is one whose engine call fails, that is not ready within a minute, or whose gateway ends before
  `ygg` has its address. After it `ygg` waits 1 second, after the next one in a row 2, and then 4, and an interrupt or the
  run's end ends the wait. No wait follows a gateway that had been ready.
- **When `ygg` gives up:** at the fourth end within ten minutes, at the tenth end of the gateway's life, and after three
  first starts that fail. A start that fails counts as an end. These counts are of one `ygg`: they start again at a
  resume. The live sessions end, and the run stops with `the gateway of <endpoint> ended N times in M minutes (last:
  <reason>). This is a fault of the factory, and no attempt was spent. Until the resume, a leaf may hold uncommitted
  work of its session. Run: ygg doctor. Then: <command>`, where the sentence about the leaf is there only when a session
  ran, and the command is the run's own `ygg run resume`, with no other hint under it and nothing after it. The sessions
  at the other gateways go on to their end, and no new one of the run begins.
- **The end.** The containers, the network and then the sockets are removed when the run ends, is interrupted or panics.
  A container that could not be removed earlier is tried again then, and one that is still there is named. At the end,
  each wait for the engine or for its client ends after 30 seconds, so one that does not answer holds `ygg` up and never
  for ever.
- **The socket for a server on this machine** (change model-endpoints, R22; `internal/relay`). A
  container cannot reach a model server that listens on `127.0.0.1` of the host. So `ygg` listens on a Unix socket, and
  passes the bytes of each connection to the one address of the endpoint: an IP address and a port of this machine,
  given at the start, never a name. It looks at no byte.
  - The folder is `ygg-relay-<run>-<8 random hex digits>` below `XDG_RUNTIME_DIR`, one for each endpoint, with mode
    0700. `socket` in it has mode 0666, since the container's user is not `ygg`'s, and gets its name once it has its
    mode. The socket is what is mounted, never the folder. A runtime folder that is not set, is a link, is another
    user's or can be written in by others is refused, and so is a path above 107 bytes, before anything is made. So is
    what the gateway would refuse later: a link above that folder, one above that another user can change (the sticky
    bit, as in `/tmp`, is enough), and a comma, a quote or a control character in the path. The message names
    `XDG_RUNTIME_DIR` and what to change.
  - When one side ends, both are closed, also when it only sends no more. What the server sent before arrives first: when
    it ended while the session was still sending, `ygg` reads and drops the rest for at most a second, since a client
    whose write fails can lose an answer such as a 401. While a server reads nothing, `ygg` looks once a second whether
    the session is still there. A server that is not there closes the connection, and the socket stays. A silence has no
    limit here.
  - At most 128 connections are open at once, so that a container cannot use up the open files of `ygg`. More wait.
  - At its end `ygg` closes every connection and removes the folder. A `ygg` that goes on with a run, with the run's lock
    held, removes the folders that a dead one left of it. `ygg` also locks each folder, and the kernel ends that lock
    with the process, so the folder of a living `ygg`, such as one in a copy of the project, stays and is named. Only the
    socket and the empty folder are removed, and no link is followed.
  - No message holds the address or the path of the socket.
- **The sockets of a run** are made before the gateways open, one for each endpoint on this machine, so one that cannot
  be made stops the run with no gateway. Before the first, with the run's lock held, the folders go that a dead `ygg`
  left of the run. A gateway that is started again keeps its socket.
- **No session ends the gateway of the others.** The program ends at a line that it does not take, so `ygg` writes none:
  `Begin` and `Small` refuse a model's name of more than 200 bytes, another program and another word of effort first. A
  test writes each value that comes from a config, a graph or a session at its limit, and beyond it.
- **Known limits.** A gateway that hangs without ending is not started again. `Begin` gives up on it after 30 seconds,
  and a role with no silence limit and no time cap could stand still in a session of it.
- **The log** `gateway.jsonl`, in the run's folder, is one for all gateways and holds one JSON object a line, each with
  its `endpoint`, since each gateway counts its sessions from `s1`: a session's counts by path, model and status, its
  refusals, the value of `anthropic-ratelimit-unified-status` of a 429, each restart, and the end of a gateway that
  `ygg` gave up on. A session has at most 200 lines of refusals and header values, then one that says how many were left
  out; its counts are beside them. Of the refusals with no live placeholder the first 100 are written, and then lines
  that count the rest, at most one a minute and one when the gateway ends. The token and the placeholders are taken out
  of every value, and an error type or a header value that is not of the gateway's own form (`a` to `z` and `_`, at most
  64 and 32) is written as `other`.
- **The token** is in no file, argument, variable, message or log of `ygg`, and neither is a placeholder.
  A session may quote its placeholder: `ygg` cuts it out of what the session hands back, its error and the gateway's
  refusals before it records them, and writes `[placeholder]`. The transcript is what the agent wrote, and is left as it
  is, so it can hold the placeholder, which no gateway takes after the session. The gateway's address may be recorded: it
  is a fixed name inside the run's network.
- **`ygg sandbox build`** builds the gateway's image, once for all realms, and prints its tag. It builds it after the
  stacks and the services, so a failure takes none of them, and leaves an image that is there.
- **`ygg doctor`** says, when a role needs a gateway, whether the engine has that image, and else the command that
  builds it. It names the gateway containers and networks that are left, found by the label `dev.ouroboric.ygg.gateway`.
  The label alone does not decide: the run is a run id, and the names are `ygg-gateway-<run>-…` and `ygg-gw-<run>`. A
  label's text is printed with no control character. It also names the socket folders that are left of the project's
  runs. It names none of a run that the project's folder holds no record of: there is no secret in one, and that run's
  next resume removes it.
- **`ygg run clean`** removes the gateway container and network of a run of the project that no `ygg` works on, whatever
  status the run records, never by force. It reads the run's lock again before it removes a network. It leaves and says:
  one of a run that the project's folder holds no record of, with the engine's command for when no folder has the run;
  one of a run for which it cannot tell; and a container that runs or is paused, with its network. A gateway whose `ygg`
  is gone ends by itself after eight seconds, unless it is paused: that one holds the token until a person removes it. A
  live run's stays without a word. The socket folders of such a run go too, after its network, and the lock is read again
  before each.
- **`ygg run rm`** removes all of these with the other leftovers. It removes nothing of a project, neither a container
  nor a folder, while a gateway of a run that goes runs or is paused, or cannot be told: the folder is what ties a
  gateway to its run.

### How a failed session is judged

A session of a run with a gateway is judged by what the gateway reported of it, and never by the program's words, which
say `Failed to authenticate` for every 403. A session that succeeded is not judged, and neither is one that the operator
interrupted. A session without a gateway is judged by its adapter alone. The first row that fits decides:

| What happened | Kind | The run |
| --- | --- | --- |
| a gateway reported `rejected`, for any session; the message names the endpoint and where its credential comes from | fault of the factory | stops at once with every live session, also one of a role that needs no gateway, exit code 1 |
| an answer to it held signed reasoning that its program would not send back, as OpenCode at an own endpoint (change model-endpoints, R19) | fault of the factory | this session ends at once; those beside it go on to their end; then the run stops, exit code 1 |
| the session reached its cap on turns, tokens or time, or its silence limit | as the adapter says | as without a gateway |
| its last answer was the provider's 403, or a 401 that nothing confirmed | fault of the factory | the sessions beside it go on to their end; then the run stops, exit code 1 |
| its last answer was the provider's 429, and `anthropic-ratelimit-unified-status` does not begin with `allowed` | quota | pauses at once, exit code 4 |
| its last answer was the provider's 429, and the value begins with `allowed` or there is none | transient, and quota at the last try | tries again; then pauses, exit code 4 |
| its last answer was a refusal of the gateway | fault of the factory | as for a 403 |
| the gateway cannot be started again | fault of the factory | stops, exit code 1 |
| the gateway ended while the session ran, or its connection to the provider broke and no later answer followed | transient | tries again; then stops, exit code 1 |
| the gateway lives and did not report the session's end in time | transient | tries again; then stops, exit code 1 |
| the session sent no request, and a request with an unknown placeholder came while it ran | fault of the factory | stops, exit code 1 |
| nothing of these | what the adapter says | as without a gateway |

The rows for the provider's 401, 403 and 429 are those of `claude`. At any other endpoint, which speaks the protocol
`openai`, these stand in their place (change model-endpoints, R25; `openAIKind`):

| Its last answer | Kind | The run |
| --- | --- | --- |
| 402 | quota | pauses at once, exit code 4 |
| 429 | transient, and quota at the last try | tries again; then pauses, exit code 4 |
| 400, 403, 404, 413 or 422, any other 3xx or 4xx, or a 401 that nothing confirmed | fault of the factory | the sessions beside it go on to their end; then the run stops, exit code 1 |
| 408 or any 5xx | transient | tries again; then stops, exit code 1 |
| none: the session sent requests, and none had an answer | transient | tries again; then stops, exit code 1 |

- **An answer that failed after it began well,** with an `error` in it, is judged by the code of that error, and as a 5xx
  when it gave none. An answer that was cut is judged by its code too, and without one by its error status. Only a cut
  with neither, or with a status of success, is a connection that broke. None of these spends a loop attempt, and the
  message names the endpoint as the config does.
- **A silent server.** The last row above is for a session whose requests all had no answer, when nothing else says why it
  ended. A session that reached a cap, its time or (but for the next point) its silence limit, or whose sandbox ended, keeps that
  reason. So does one that asked nothing, or had an answer and worked on without a request: that server was not silent.
- **A server that falls silent**, away from `claude`. When the silence limit ends a session, and the last that the gateway says
  of it is a request that got no answer (`Report.Left`), the server was silent: the session is tried again, and spends no
  attempt, also when earlier requests had answers. The gateway gives the line of such a request before it says that the
  session ended, so `Finish` has it. The message says to look at the server, and names the longer `inactivity` that one that
  is only slow needs. When the last answer was a passing fault, a 402 or a connection that broke, the program
  only waited for its next try, and the row of that answer decides. When the gateway ended with no answer after it, or did
  not report the session's end in time, its row decides and no attempt is spent. With none of these the program stood still,
  and the limit is its own. A server that
  begins an answer and then stops cannot be told from a program that stands still, and counts as that.
- **A new try is said** at every endpoint, on the terminal as in the ledger (`retry`): one line with the session, the reason,
  the wait and which try of how many it is, and no address of the endpoint.
- **What to do.** After a 402 the message says that the credit is used up, and after a 404 that the model's name or the path
  may be wrong, as for a small request. For a 401 at an endpoint with no credential it says where the config takes one.
- **Signed reasoning.** A session that succeeded before it was ended is kept, since nothing had to be sent back after its
  last answer. The message names the step, the model and the endpoint, and the ways on: pi as the agent, or another model,
  where the config or the graph chose it, and then `ygg run resume`, which reads the choices again. A small request whose
  answer holds such reasoning stops the run with the same message, before the first session. A few tokens may show none.
- **The last answer** is the last one to a request other than `HEAD /api/hello` and `count_tokens`. At `claude` a cut
  connection is no answer. At any other endpoint, a request that the session left before an answer came is none: the
  gateway gives it a size and no status, so it is in `Report.Sent` alone, and what came before or beside it stays the last. When the
  gateway's report did not come, the lines that it wrote before stand for it.
- **A fault of the factory** and a 429 spend no loop attempt. The message names what was refused, or the provider's
  status and error type. A message that stops or pauses the run says that the leaf holds the uncommitted work until
  the resume; that of a gateway given up says that a leaf may hold it. After the refusal of a path, query, field, type, value, model, encoding or upgrade, the same build would
  refuse again: the message says so, and the hint to
  resume is not printed under it.
- **The message of a pause** gives the header's value, and says that a quota is used up only for `rejected`.
- **Which gateway.** What the ledger and `run.json` keep of a gateway names its endpoint, since a run can have several. The same
  warning of two endpoints is kept for each.
- **Warnings.** A run that is done ends with one warning for each thing that a session was refused and still
  succeeded, and for each request to count tokens that was refused or failed. A report keeps 200 refusals and 200
  failed counts of a session, and a run keeps 50 warnings; one line says how many more there were. A warning has no
  control character.
- **An interrupt** while a session begins is the operator's, and no fault of the factory.
- **The silence limit** is read from the words of Gleipnir's runner, the one place where words decide; a test runs
  that runner and pins them. They count only at the end of the error, since the error of another failure ends with what
  the program wrote on standard error.
- **Who gives the gateways.** `run` opens them before the first sandbox that gets one, on a resume too, and closes them
  with the run. One that did not start fails the node with that reason, and this `ygg` does not try again. The engine
  asks the run's `Gateway` for each try and ends it afterwards.

## Metrics

`ygg view metrics` (package `internal/metrics`) reads a run's folder and writes nothing. It verifies the ledger's hash chain
against the anchor in `run.json` and refuses a ledger that does not verify. It reads `run.json` for the few fields it
needs and ignores the rest, so a run written by another build of ygg stays readable. Session lines add up to the usage
(the run's own totals repeat them and are not counted); the sum is checked against `run.json` and a difference is a
warning. A line from before endpoints does not say whether its session was paid or on a local model: `older.go` keeps the
rule of that time, by the agent and the model, so an older ledger gives the same figures. A line of a session at an
endpoint holds the common name of the model, the endpoint, its own name for the model and whether it is paid, and these
decide. Its key in `by_role` and in the harness's counts ends with `at <endpoint>`. `local_sessions` counts the sessions
at an endpoint of the operator's own that is not paid. The small requests are a part of the run's usage
of their own (`small_requests`), of no role and no session; an older ledger has none. "By role" and the range of runs show
what was billed beside the cost, each with its own mark of an estimate. The time between a `gate_pending` and its decision is an approval wait; the time from a failure, a pause or a
killed process to the next `run_resumed` is stopped time; neither is the factory's. Grading after `run_finished` is
grade time. A finding line says whether a check or a reviewer raised it (`ygg.finding.origin`), a dispute that could not
be used is a `dispute_ignored` line, and every run records the build of ygg that wrote it (`ygg.factory.version`).
An escalation whose note starts with `check-unavailable` counts as one escalation and is not the end of its loop
(spec §7.3): nothing judged the work, so the loop ends where it ends after it, and a service that was down costs no
first pass and no attempt.

`ygg view metrics --ledger <file>` reads a ledger file with no chain check, as `ygg-cost.sh` and `ygg-repair-path.sh` did,
outside the guarded ledger package. A run id is still verified against `run.json`. The repair path is three steps:
`finding_raised` on node N, `node_finished` on exactly N, then `finding_closed`, keyed by finding id. It is read from the
ledger lines and is not the harness's `repaired` count.

The operator's judgements (`ygg run score`, `judgements.json`, `ygg.judgement/v1`) are a score from 0 to 10 with what went well and what went wrong, of the run or of one task. A new one replaces the last of the same run or task in the file, the ledger keeps each as a `judged` line, and the record carries the file's list.

The experiment record (`ygg run record`, `record.json`, `ygg.run-record/v1`) is the same figures with the run's setup, each
task's size and findings and the harness's health; `ygg view metrics --json` prints it, validated. The setup's hashes are
the ones `run.json` keeps: the graph's and the realms', and each prompt's and skill's, which the run takes from the
bytes it reads (`prompt_sha256`, `skill_sha256`), so a file changed later does not change a record; the record never
reads the prompts again.

A library run's record also holds `process` (graph, version, fingerprint, local, parts and params), read from the run's process pack, never from the libraries; a legacy run's has none. `ygg library pin` moves a library's pin in `umbrella.yaml` and touches no run in flight.

A run uses one set of instructions: a session whose prompt or skill no longer hashes as the
run kept fails its node before it starts ("the prompt X changed during the run …; start a new run"). The lines of a task come from `git diff --numstat` in its
leaf, from its loop's base to its merge's commit, with nothing checked out; blocked answers and notes come from the
kept outputs, hash-checked and validated, never from prose. The harness counts, by "role agent model" (and the endpoint), the outputs
refused (`output_refused` lines), those of them that were a session at its turn cap (`turn_limited`, the lines with
the note `turn-limit`; never above `refused`) and those a repair mended (`repaired`). What it cannot read is a warning, not an error. A run
started before `run.json` kept the hashes and resumed by a build that keeps them has the hashes of what it read after
the resume only: the record names each prompt of the graph's nodes and each skill with none.
The engine writes `record.json` whenever a run ends, done, failed or stopped, and before a node that reads the `record`
input. A record that cannot be built or written is a warning of the outcome that names `ygg run record`, never a failure,
and the outcome gives it once at most: the record written at the end stands for any written before.

The retrospective is an ordinary agent node after the grade: a scratch node that declares the input `record` and returns
`ygg.retro/v1`, with its own role, `retrospective`, in `factory.yaml`. A run that fails before it, the grade included,
gets none, and a retrospective that fails fails the run with the grade kept in the record. Its record input is the
record without the judgements and without its own answer, and of the hidden suite the score's totals only (no
category, no test); it is built apart from the whole record, so a record.json that cannot be written does not stop it.
Its workspace holds `ledger.jsonl`, a copy of the ledger with no `judged` line, without the login name of a person who
answered (`ygg.person.login`), and whose grade lines lose their result and note, and `transcripts/`, a copy of the
run's transcripts in name order of at most 2,000 files and 64 MiB: a file larger than the bytes left is skipped, and
its prompt says how many were skipped or left out. A `transcripts` folder that is a link is refused. Its kept answer
is the record's `retro`.

`ygg view metrics` counts the compactions of a session's context (`Usage.Compactions`, from the ledger's `ygg.usage.compactions`) beside
the turns, for the run, each role, task and leaf, and keeps the run's total in the record. It is `omitempty`: a ledger from before the
field has none. `--compare` has a `compactions` row (lower is better), left out when both runs have none. No cap or gate reads it.
`ygg view metrics --compare <runA> <runB>` lays two runs side by side: what differed in the setup, the metrics with the delta
B minus A, and a verdict for success criterion 7 (the metrics that improved, the ones that got worse, and whether the hidden
score held). Runs of another brief, task version, suite or mode are marked not comparable, with the reason, because
their scores are not on one scale. The place of a step, so its endpoint, the name of the model there and whether it is
paid, is a difference of its own beside its agent, model and effort. A cost that is an estimate is marked. A pair that is not comparable gets no verdict, only
`verdict: not judged: the runs are not comparable`. Metrics with no direction, such as the reviewer veto rate, are shown
and never judged.

`ygg run report` (package `internal/report`) renders the run report of spec §10.3 as Markdown from the same checked figures,
the interventions with their notes, and the loops' records in `run.json`. With `--commit` a copy is committed as
`docs/runs/<run-id>.md`, because a project ignores `.factory/`; for a run in a copy it is refused before anything is written.

`ygg view board` (package `internal/tracker`) is the local tracker of spec §10.4: it projects the tasks of the project's newest run
that has any, and of each older one that is not done, into the `Board` of Gungnir's `Tracker` interface. The tasks are those of
the `features.json` that names the run, else those in its `run.json`. Two runs can hold one task id, so each run's cards pass
Gungnir's `Validate` and the whole board need not. A task that is doing is in progress while its implementer
works, verifying once the checks and reviewers judge it or its loop has passed, and in needs you when the run stopped at
one of its gates, is paused, failed, or ended with the task still doing. The operator's list of projects for `ygg view board --all` is local configuration (`projects.yaml` in the config folder), never part of a tree.

`ygg backlog` (package `internal/backlog`, commands in `internal/cli/backlog.go`) works on the items of the project's own
tracker with five commands: `ygg backlog list`, `ygg backlog get`, `ygg backlog add`, `ygg backlog update` and
`ygg backlog delete`. The tracker config comes from two places: the `tracker` block of the project's umbrella.yaml (type,
stage map, `moves`), and the operator's entry in the `trackers` list of factory.yaml, matched by the project's `origin`
remote or, with no origin, by its absolute folder path, which gives `command`, `scope`, `url` and `token_env` or `token`. `ygg` runs
the adapter program once for each request, without a shell, in the project folder, with a fixed 60-second limit. Every request carries `mapped_states`: every state word of the stage map, each once, in stage flow order (triage, ready, active, review, done, dropped) and then as the map lists them. It says nothing about stages; `ygg` alone applies the map. With no state word in the map, the field is left out. Its
environment holds only `PATH`, `HOME`, `TMPDIR`, the locale variables and `YGG_TRACKER_TOKEN`, which is set to the
entry's token: the answer of `token.command`, or the variable that `token_env` names, and `CONTAINER_HOST` as below. It refuses a factory.yaml inside the project, since a run could change it. `ygg backlog`
is not `ygg view board`, which shows a run's own tasks. Exit codes: 0 done, 1 the adapter failed, 2 refused.

Settings and the answer (tracker protocol version 2):

- An entry with `settings` sends every request but `describe` in version 2, with the settings in its `target`. The
  adapter's `describe`, asked in version 1 without them, comes first; an adapter whose `versions` lack 2 is refused
  (exit 2) and gets no other request. An entry without settings, or with an empty map, sends version 1 as before. `ygg`
  reads one setting, `run`; it prints none and writes none into a run's folder.
- With `run: container`, and only then, the adapter's environment holds `CONTAINER_HOST` with the config's
  `sandbox.engine`, never `ygg`'s own. The entry is refused, before the token is asked for, when the config names no
  `sandbox.engine` or has `sandbox.mounts`.
- Every answer is checked with Gungnir's `ValidateTrackerAnswer` before any part of it is used, after the token is
  removed from it. An answer has the version of its request, or version 1 when it is an error.
- An item's text that a person is shown, and the title a run takes from it, are plain text: a control character is a
  space and a character that is not seen is dropped, while `--json`, `item.json` and the body in a brief keep the exact
  text, `--json` and `item.json` with control and format characters written as `\uXXXX`.
- `not_sent`, `stale` and `as_of` print on standard error, beside an error too, one line each, cut at 500 characters,
  with no control character and no character that changes the direction of text (`backlog.News`, `backlog.Tame`).
  The text of an `error` answer (`message`, `state`, `states`) is cut and cleaned the same way where it prints; the
  token is taken out of it and of the news also where the adapter wrote it with escapes. Standard output and the exit
  code do not change. An update answered with `not_sent` and no error is done: a run saves
  the item's new state and keeps nothing in `tracker-pending.json`.

`ygg run start --item <key>` starts a run from a tracker item. As built:

- Start: it reads the tracker as `ygg backlog` does, and refuses with exit 2 and no run on a missing config, a failing
  describe or get, a stage other than `ready`, or a key that `runname.Valid` refuses. Naming the item is the approval.
- Brief: `brief.md` holds the item fenced as data, with the operator's notes (`--brief`) last.
- Copy: the run keeps `item.json`; the `run_started` ledger entry carries the note `; item: <key> sha256:<hash>`, and
  run.json holds `item`, `item_sha256`, `item_revision`, `item_state` and `item_sent`.
- Reference: the key is the run's `reference`, and the item's title is its `title`.
- Moments: `started` when the run starts, `needs you` when it stops for a person, and `delivered` when it ends done and its work is delivered. A
  failed delivery is a `needs you`, and the resume that delivers keeps the `delivered` for the next command that may ask for the tracker's credential (`keepMoment`).
  Only `ygg run rm` at level `run` or `clone` of an unfinished run sends `ended: given up` today.
- Comment: one comment with the id `ygg-run-<run-id>`, edited in place at each moment.
- Moves: with `moves` on, the item goes to `active`, `review` and `ready`, each request with `state` and `expected`; the
  move is skipped on `moved`, `unknown_state` and `transition_refused`.
- Can: when the adapter's `can` is false for a comment or a move, that part is not sent.
- Privacy: a private project's comments to a public tracker, or to one that does not say, hold only the moment and the
  run's id.
- Stops: at a stop, the item's revision is checked against `item_revision` before the run goes on.
- Pending updates: an update the tracker cannot take is kept in `tracker-pending.json` and sent at the next `ygg run`
  command on the run, or by hand with `ygg backlog update`.
- News: what the adapter says about its copy prints as for `ygg backlog`, on each request of a run.
- Credential: the adapter runs with the environment of `ygg backlog`; the credential is written nowhere (not in run.json,
  the ledger, `item.json` or `tracker-pending.json`), and agents never run the adapter.
- What does not change: a run with no `--item` starts, runs and ends as before, and the gates, checks and reviewers are
  the same. Odin opens no pull request; a person moves the item to `done` with `ygg backlog update <key> --stage done`.

`ygg view status --watch` is the live view of spec §10.3: it prints the status block again until the run stops running, with the
node that runs now (`metrics.Current`, the end of the ledger, read while another process writes it). The lines `project:` and
`folder:` are the operator's project and the folder of the run's records, so a script needs no rule of its own to find them.

`ygg bridge` (packages `internal/bridge` and `internal/cli`) is Yggdrasil's side of the Harbor bridge: the start line,
then `spend`, `upload_dir`, `selfcheck` and `done` requests, one at a time, each answered with its id. A reply for another
id, a refusal and a line over 1 MiB are errors. The run, its checks and its sandboxes are the same as for `ygg run`; the
Harbor verifier, not Odin's grader, scores the product.

## Graph editor

The graph editor draws a graph pack as a map, with the text of its `graph.yaml` beside the map and a verdict of the
checks (the graph editor spec of 2026-12-08, §2). Its model is package `internal/graphmap`: `Build` reads one pack
folder and gives the pack's view, Gungnir's `ygg.graph-view/v1`. The view holds the text of the graph file; every node,
and every reviewer of a loop, with the first and the last line it takes in that text; a node's keys in the file's
order, each value as JSON; what Gungnir sets when the file does not (a loop's attempts, the returns of a `back_to`, the
node a gate re-runs, a fanout's reviews); and a ref for every key that names another node. A node starts on the line
of its dash and ends on its last line of text: the blank lines and the comments before the next node belong to no node.

A line of a view is exact, or `Build` gives no view: a later slice writes the file at these lines. The contract accepts
some graphs the model does not map, and for each `Build` returns an error that names the file, the line and the
construct: a file that is not UTF-8 or that has a line break other than LF or CRLF (the YAML library counts those lines
and the page does not); a list of nodes or reviewers in flow style, so a graph written as JSON; a list or an entry
shared through an alias; a merge key; an explicit key (`?`); and, as the last value of a node, a block scalar with an
indentation indicator, an anchor or a tag, or a quoted value with an anchor or a tag. The package's doc comment holds
the list. A line is blank only when it holds spaces and tabs, as YAML has it: any other space of Unicode is text.

The model gives the contract part of the verdict (spec §3.4): `schema.LoadPack`, `schema.ParseGraph`, then
`Graph.CheckPrompts`, each with the absolute folder, as a run calls them, so a refusal has the words of a run. A pack
the contract refuses is still a view: it holds the refusal, the file's text and no node. A pack whose graph file is not
there is such a view too, with the words of the read that fails in a run. An error is for a pack that cannot be read at
all: no folder, no `pack.yaml`, or a pack that names no graph. `Build` reads `pack.yaml` and the graph file only when
each is a regular file of the pack, at most 1 MiB: a symbolic link, a folder, a pipe or a larger file is an error
before anything is read or parsed, since `Build` runs before the run's own refusal of links (`realm.Load`). The
machine part of the verdict is not the model's. `Build` validates every view against its schema before it returns it.
The package imports Gungnir, the YAML library and the standard library, and no other package of Odin; a test reads its
imports.

The editor has three parts:

- The model is `internal/graphmap`. It reads a pack and gives its view and the contract part of the verdict.
- The server is `internal/graphserve`. It lists the packs, adds the machine part of the verdict from the checks a run
  makes before it starts (`internal/run/graphchecks.go`), and answers on `127.0.0.1` only, under a key that is new for
  every server.
- The page is a set of files embedded in the server. It calls the server's `api` routes and nothing else. Two of its
  scripts know nothing of the browser, and tests run them in Node: `layout.js` places the boxes and the arrows, and
  `pick.js` says what a box and a pick show. For a picked node `YggPick.rows` gives a row for each key, with its
  sentence from the store's `about`, what `factory.yaml` gives the role, what each input stands for, and what the
  prompt's button asks `api/prompt` for; `page.js` draws the rows and holds no word of a key. A row's `value` is what
  the file or `factory.yaml` holds, drawn in the mono font; its `note` is the page's own words where there is no such
  value (a role `factory.yaml` does not define, a role with no model, the prompt of a loop with `realm: leaf`), drawn
  in the interface font.

  The realm preview says what it does. `YggPick.realmWords` gives the line under the top bar, which is the picker's
  description, and the sentence of a picker with no realm. `YggPick.realmNotice` gives the notice of a picked realm:
  each loop with `realm: leaf`, with the number and the names of the checks it takes from that realm, and a button
  that picks the loop.

  The legend is a panel over the map's left side, which a toggle of the map's row opens. `YggPick.legend` gives its
  entries: one for every look of a box, for a closed frame, for a closed and an open stage, for every look of an
  arrow, for the mark of the pick and for each of the eight states of a run (a glyph and the word of
  `YggWatch.markWord`), each drawn as the map draws it. The sentence of a node kind is the store's, and the sentences
  of the lines, the mark and the states are the page's. `YggPick.arrowLook` and `YggPick.arrowWords` decide the look and the words of an arrow, and
  `page.js` draws both from them, so the test of the legend (`testdata/pick/legend.js`) fails when the map gains a
  look that has no entry. While the legend is open the map has the legend's room at its left, and a box under the
  legend counts as out of view: one that takes the focus is scrolled clear of it.

  Fit is a toggle (spec §3.6): `state.fit`, kept in the browser as the legend is, and said by `aria-pressed` on the
  button. One function, `fitAgain()`, fits the map when Fit is on and does nothing when it is off. `drawMap` (so a stage or a frame
  that opens or closes, the level button, another realm and another pack), `setLegend`, `showPanel`, `refit` and the
  window's resize call it. `zoomBy(factor, at)` turns Fit off (the wheel calls it with the pointer as `at`, so the point under the pointer stays under it), a second press on Fit turns it off and keeps the scale, and a pick
  changes no scale. `YggPick.fitWords` gives the button's name.

  The wheel and the drag: `onWheel` on `#map` (a listener that is not passive) returns when there is no map, and otherwise
  calls `preventDefault` on every turn (Ruling 61). It zooms by `YggPick.wheelScale` when the turn is more vertical than
  sideways and Shift is not held, and turns Fit off then even if the scale does not move; any other turn it scrolls
  sideways itself (by `deltaX`, or `deltaY` with Shift), never up or down. A press of the main button that moves more than `DRAG_FROM` (4 px) drags: the scroll follows the pointer,
  the pointer is captured when the drag starts, and the click that ends it is stopped in the capture phase before it
  picks. `#map` shows no scroll bar. `YggPick` holds the zoom constants.

  The map's controls are one row, `#map-tools`, in three groups: Legend (`#legend-toggle`); out, in, Fit, the level
  button (`#level-toggle`) and the scale; File (`#file-toggle`). The top bar holds none of the three toggles. The
  level button shows `YggPick.level(folds, closed)`: Overview when there are folds and every one is open (a press
  closes them all), else Details (a press opens them all). `showLevelWord` sets it, and every write of
  `state.closed` is followed by it. With no map only File shows. The row wraps; Fit has the bar's pressed look.

  The map has two levels (spec §3.6). `YggLayout.layout(view, closed)` takes a list of ids: each top-level `foreach`,
  `fanout` or loop it names is one box of a fixed size, marked `closed`, and nothing inside it has a box. An arrow that
  crossed the frame's edge ends at that box, and arrows that become the same (same ends, same kind) are one, which is
  implied only when each of them is. An id that is no top-level frame changes nothing, and with no list the result is
  the layout of every frame open. `pick.js` decides the rest: which frames are top-level (`frames`), what a closed
  one holds in words (`holds`), the names of the controls, which frame holds a node, and which frames stay closed
  when a view arrives (`closedIn`: all of them for another pack, the same ones for the same pack with another realm).
  `page.js` keeps the set of closed ids and draws: a pick of a node inside a closed frame opens the frame first, and a
  frame that closes with the pick inside takes the pick.

  Stages are a third grouping of the top level, and the rule is in `layout.js` once. The top-level row is made of
  columns (a node that reviews a node before it joins that node's column). Each top-level gate, in order, takes the
  node its first `reruns` names; when that node is a top-level node before the gate, a stage starts at its column, or
  the gate joins the latest stage when its column is in it or before it. A gate whose node to send back to lies in a column after the gate's own makes no stage. A stage runs to the column before the next stage, and the
  last one to its gate. A gate with nothing before it, and a view with no such gate, make no stage. The result of
  `layout` has `stages`: for each, `id` (`<gate id>#stage`), `name` (the gate's id without `-gate`), `gate`, `nodes`
  (the ids of its top-level nodes, in order), its rectangle and `closed`. A stage whose id is in `closed` is one box of
  kind `stage`; nothing in it has a box, whether a frame inside is named in `closed` or not, and its arrows end at the
  box as a closed frame's do. An open stage moves no box: with nothing closed, `boxes` and `arrows` are what they were
  before stages. `pick.js` and `page.js` take the stages from that result and work none out. `YggPick.folds` gives
  what opens and closes (every stage, and every top-level frame in no stage), `foldOf` the stage or frame that holds a
  node, and `aboutStage` what a stage says. The page draws an open stage as a dash-dot outline from above the arrows'
  lanes to under its boxes, with its close button, name and the word `stage` at the top; the room it needs is given
  in the drawing's bounds, not by moving boxes. The page never closes a frame that is in a stage, and a stage that
  closes with the pick inside leaves nothing picked.

The server has three `api` routes for the packs, all `GET`, all under the key: `api/store` lists the packs (each with who does
the steps of its graph, and where, as far as the config alone tells: `run.StepChoices`), the roles (with the
reasoning, images and inactivity `factory.yaml` sets for each) and the realms, with the contract's words (`about`);
`api/view` gives the view of one pack; and `api/prompt?pack=&node=&realm=` gives the text of the prompt a run gives the
session of one node, as `text/plain`. The route finds the file from the graph it parses, by the node's id or a
reviewer's session key (`<loop id>-<reviewer id>`), never by joining a value of the request to a path. A loop with
`realm: leaf` takes the implementer prompt of the realm named by `realm`. It opens two files of the pack, `pack.yaml`
and the graph file, and the one prompt file the node names, and no other: it does not read the other prompts of the
pack. Each is read only as a regular file of the pack or the realm, of at most 1 MiB (`graphmap.ReadFile`, which
looks at every part of the path first): a symbolic link at any part, a folder or a pipe is a 422, and nothing behind a
symbolic link is read. A realm whose implementer is a link or a folder is a 404, since the store does not hold it.

The server also reads the runs of one project, `Options.Project`, and with `Options.Work` those in copies of it, through one `runview.Reader` that keeps at most 16
runs (the watch spec of 2026-12-09, §3.8). `api/runs` gives the list of the project's runs, Gungnir's
`ygg.run-list/v1`. `api/run?id=<run id>` gives the view of one run, `ygg.run-view/v1`. `api/view?run=<run id>` gives
`graphmap.Build` of the pack the run pinned, with no machine part; `api/view` takes `pack` or `run`, not both. A run id
is compared with `run.ValidID` before it is joined to a path, and a missing or repeated one is a 404. What is not
there (no such run, no `run.json`, a pack that is gone) is a 404. What is there and refused (a `run.json` that
`run.LoadStateToRead` refuses, a file over its limit, a symbolic link on the path, a pack that gives no map) is a 422, with
the reader's words. Each answer is held to its schema before it is sent, and a run's view to `RunView.Check` too: one
that breaks its contract is a 500. The routes are in `internal/graphserve/runs.go`, behind the same guard of the host,
the key and the method.

`ygg graph` (`internal/cli/graph.go`) starts the server. The server writes only by starting a process: `POST api/approve?run=ID` (body `{gate, stop, since, seen, note?}`: the node that waits, the approval point there, the time of that stop and its code, as the page showed them, `waiting.since` and `waiting.seen` of the view) and `POST api/reject?run=ID` (body `{gate, stop, since, seen, reason}`) start `ygg run approve` or `ygg run reject` for the pending gate, detached, and answer `202 {run, gate, started}`; the process's arguments are `run approve|reject RUN GATE --project DIR --seen CODE [--note TEXT | --reason TEXT]`. An answer counts only for the very stop that the person saw: the server compares the stop and the code with `run.json` and the time with the last `gate_pending` line of the node, read as the view reads it (`runview.Reader.PendingSince`), and the command checks the code and what the stop showed, also once it holds the run's lock. A stop of an older `ygg` has no code, and the server refuses an answer to it with the `ygg run resume` that records it (409). The dashboard's delete starts `ygg run rm ID --level L --apply [--discard-unpushed] --project P [--config C]`. They refuse another origin or a body that is not `application/json` (403), an unknown run (404), a rejection with no reason (422), and a gate, a stop or a time of it that is not the pending one, a run with no gate waiting, a run another process holds the lock of, a run whose lock cannot tell (the answer names `ygg view status`, to look at the stop first, and `ygg run approve` or `ygg run reject`, which takes the lock itself) or one this server is already answering (409). A 409 for another stop has `earlier_stop: true` beside its error. The process is started through an injectable `Starter`, and prints to a file of an injectable `OutputSink` (`internal/graphserve/write.go`). `ygg graph` plugs in `AnswerLog` (DD-T05, `internal/graphserve/answerlog.go`): what the process prints goes, after a line `--- <verb> <time>`, to `answer-<gate>.log` in the run's folder (mode 0600, the gate cut to a safe name, a link refused, at most 32 KiB kept of each answer, the file begun again once over 64 KiB). The run view reads those files like the ledger (`internal/runview/answers.go`) and gives `answers` in `ygg.run-view/v1`: the last answer of each gate, its verb, `running` or `ended` (the newest is `ended` only when the run's lock is known to be free), and the last 8 lines it printed, cleaned, with the project path stripped and at most 2000 bytes. The command itself writes nothing. `--project` names the project, `.` by
default, and the command makes it absolute. `--run <run id>` names a run of the project. The command refuses a value
that is not a run id in the words of `ygg view status`, `"ID" is not a run id`. It finds the run as every command does
(`runcopy.FindRun`) and serves the folder that the run is in. It refuses a run that is not there, or
that is neither a folder nor a symbolic link, with `no run ID in DIR`; the server refuses the link. The address it
prints then ends with `#run=<id>`. With no argument and no `graphs` section, the command needs `.factory/runs` in the
project, a folder or a symbolic link.

## Layers

`ygg layers` (`internal/cli/layers.go`) says what the layers above a repository ask of it. The repository is the one that holds the current
folder. The rules of the check, and what it reads, are in Gungnir's `docs/architecture.md`, "Layers".

- `ygg layers check [--children] [--parent <owner>/<repository>]` is the check of Gungnir's command `layers`, from the same package: the same
  lines with `ygg layers` as the first word, and the same exit codes. It has no `--repo`, so a message about an address that is not known asks
  for `GITHUB_REPOSITORY` or the remote `origin`. The names of the options stand in one place, `layersFlags`.
- `ygg layers show` takes no option and prints four parts. A part with nothing in it says `none`.
  1. The chain from the top: each layer with its address and the commit that was read. The last one is the `working tree`.
  2. The rules, each under the layer that owns it: ID, word and title.
  3. The merged data files, with the layer that set each value and each entry of a list.
  4. The exceptions in force, with ID, rule, layer and last day: those of the chain whose `date` is today or earlier, in UTC, that have not
     expired, and whose scope covers the repository. When the address of the repository is not known, the scope does not count, and it is shown.
     A record that the check reports is left out, such as one for the rule of another layer, or one that does not say who approved it. When
     one file holds an ID twice, both records are left out.
- `show` does not judge. Its exit code is 0 when the check would find a problem, and its last line then says how many and names
  `ygg layers check`. When the scope of an exception could not be checked, since a repository below its layer could not be read, the last line
  says that not all could be checked, and the exit code stays 0. When a layer of the chain cannot be read it prints the reason on standard
  error and nothing on standard output, with exit code 2.
- `show` prints two values that differ for the check in two ways. A text that could be read as another value stands in quotes, as in JSON:
  one that looks like a number, a day, `true`, `false` or `null`, one that starts with a quote, `[` or `{`, an empty one, one with a space at
  an end or two in a row, as before the name of a layer, and one that holds a backslash. A day that was written without quotes
  is printed as the day, `2026-12-25`, and has none, also inside an entry that is a list or a mapping, which is printed as JSON. A key with
  another character than a letter, a digit, `_`, `/` or `-` stands in quotes too, so that `a.b` is always a key in a mapping.
- A character that does not print, such as one that controls a terminal or turns the direction of the text, is printed as `\u....`.
- Neither command reads a `factory.yaml` or `YGG_HOME`, and neither changes a file of the repository. Git reads the layers with the operator's
  own settings, without the three fixed credential variables. A variable that a tracker's `token_env` names, and that is set in the shell,
  reaches git in this one fetch, since no config says its name ([Credentials](#credentials)).
- Ctrl-C, SIGTERM and SIGHUP stop both commands with exit code 2. They end the git that runs and remove the temporary folders first.
- The source of the layers and the day are a field of `command` that only tests set. No option, variable or setting reaches it.

## Depends on

- Gungnir's interfaces and its check of the layers, Gleipnir (adapters, the sandbox, the check runner, the gateway) and Jormungandr (the loop).

## Source

The v0 engineering spec, §2.1, §3, §4, §8, §10. When this page and the spec differ, the spec wins.
