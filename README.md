# odin

The orchestrator: the graph engine and the `ygg` CLI, with routing and the ledger as packages.

Part of [Yggdrasil](https://github.com/ouroboric-dev/yggdrasil), the software factory by
[Ouroboric](https://github.com/ouroboric-dev/ouroboric). Work on it from the Yggdrasil umbrella,
which holds every component as a submodule and builds them together through `go.work`.

## Build and test

```bash
go test ./...
go vet ./...
```

## Usage

```text
ygg init       [--folder <dir>] [--engine <socket>] [--yes]
ygg doctor     [--host] [--gpu] [--project <dir>] [--config <factory.yaml>] [--root <dir>]
ygg project    init [--replace] [--dry-run] [--config <factory.yaml>] [<umbrella>]
ygg project    sync [--project <dir>] [--depth <n>] [--dry-run]
ygg project    deps bump <package> <version> --canary <leaf> [--rollout <leaf>]... [--host] [--project <dir>] [--config <factory.yaml>]
ygg project    guardrails [--project <dir>]
ygg library    pin <library> [<commit>] [--project <dir>] [--config <factory.yaml>]
ygg layers     check [--children] [--parent <owner>/<repository>]
ygg layers     show
ygg endpoint   models <name> [--config <factory.yaml>]
ygg run        [start] --graph <name|dir> [--project <dir>] [--config <factory.yaml>] [--serve <endpoint>[,<endpoint>]... | --serve <run file>] [--brief <file>] [--item <key>] [--design <dir>] [--resources <dir>] [--mode <mode>] [--workspace <name>] [--from <commit> | --disposable-clone] [--wait | --no-wait] [--dry-run [--json]]
ygg run        resume  <run-id> [--project <dir>] [--config <factory.yaml>] [--serve <endpoint>[,<endpoint>]... | --serve <run file>] [--mode <mode>] [--wait | --no-wait]
ygg run        approve <run-id> <gate> --seen <code> [--decisions <file> | --note <text>] [--live <repository>]... [--merged <repository>=<commit>]... [--part <repository>] [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
ygg run        reject  <run-id> <gate> --seen <code> (--decisions <file> | --reason <text> [--overrule <finding>[,<finding>]]) [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
ygg run        retry   <run-id> <task> [--reason <text>] [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
ygg run        stop    <run-id> [--project <dir>]
ygg run        review  <run-id> <gate> [--port <port> | --export <file>] [--project <dir>]
ygg run        grade   <run-id> [--task <id>] [--project <dir>] [--config <factory.yaml>]
ygg run        score   <run-id> --score <0-10> --well <text> --wrong <text> [--task <id>] [--project <dir>]
ygg run        record  <run-id> [--project <dir>]
ygg run        report  <run-id> [--commit] [--project <dir>]
ygg run        report  [<run-id>] --redact [--config <factory.yaml>] [--output <file>] [--project <dir>]
ygg run        push    <run-id> [--project <dir>]
ygg run        rm [<run-id>...] [--level forget|run|clone] [--older-than <duration>] [--state <state>] [--workspace <name>] [--project <dir>] [--config <factory.yaml> | --no-containers] [--dry-run] [--apply] [--skip-refused] [--discard-unpushed]
ygg run        clean [--project <dir> | --workspace <name>] [--config <factory.yaml>] [--apply]
ygg view       status  <run-id> [--watch [--interval <duration>]] [--project <dir>]
ygg view       metrics <run-id|first..last> [--json] [--repair-path] [--config <factory.yaml>] [--project <dir>]
ygg view       metrics --ledger <file> [--config <factory.yaml>]
ygg view       metrics --compare <run-id> <run-id> [--json] [--project <dir>]
ygg view       board   [--project <dir>] | --all [--projects <file>]
ygg backlog    list   [--stage <stage>]... [--json] [--project <dir>] [--config <factory.yaml>]
ygg backlog    get    <key> [--json] [--project <dir>] [--config <factory.yaml>]
ygg backlog    add    --title <title> [--body-file <file>] [--project <dir>] [--config <factory.yaml>]
ygg backlog    update <key> [--title <title>] [--body-file <file>] [--state <state> | --stage <stage>] [--comment <text>] [--project <dir>] [--config <factory.yaml>]
ygg backlog    delete <key> [--yes] [--project <dir>] [--config <factory.yaml>]
ygg graph      [--config <factory.yaml>] [--port <port>] [--project <dir>] [--run <run-id>] [<name|dir>]
ygg dashboard  serve [--port <port>] | url [--port <port>] | rotate-key [--port <port>]
ygg dashboard  workspace add <name> <dir> | list | remove <name> | reindex <name> [--root <dir>]
ygg models     [--models <file>] [--folder <dir>] setup [--weights <dir>] [--state <dir>] [--price <in:out[:cache_read]>] [--model <name>] [--yes]
ygg models     [--models <file>] [--folder <dir>] start | stop | status | load <name> | template <name> | clean [--state] [--weights]
ygg models     preset <models.yaml> | server <models.yaml> [--config <factory.yaml>] | sources <models.yaml> | image [--cuda-arch <list>] | build [--cuda-arch <list>] [--config <factory.yaml>]   (advanced)
ygg sandbox    build (--realm <name|dir>)... | --all [--config <factory.yaml>]
```

Exit codes: 0 done, 1 a node failed, or a branch could not be delivered, 2 refused, 3 stopped at an approval point, 4 paused (the
provider takes no more requests for now), 5 done with tasks given up (unattended). A run that gave up tasks and could not deliver a
branch gives 1, and the list of the tasks is printed all the same.

`ygg run --dry-run` prints who does each step of the graph, with which model and at which endpoint, and starts nothing. It looks
only at the config, the graph, the places and the hosts that the project's realms open: with exit code 0 a run can still be refused, such as for its brief or a
credential. `--json` prints the same as data. When several endpoints of the config serve a model, `--serve` says which one does: `--serve home,openrouter` takes the first that
serves it, and `--serve ./run.yaml` reads a file, which can also name the endpoint of one step:

```yaml
default: [home, openrouter]
steps:
  review: openrouter
```

A run keeps its places when it goes on, whatever the config's `serve` says by then. The agents and models are read again,
and the run says which changed. When an endpoint no longer serves a step, `ygg run resume <run-id> --serve <endpoint>` gives
the steps that are left new places.

A run that you start in a terminal, or with `--wait`, leaves a process behind at each stop. It holds the run's
credentials, so an answer does not ask for them again, also an answer from a command with no terminal. It waits 12 hours
from each stop, or the `wait:` of the config; `wait: 0` leaves none. `--no-wait` or `--wait=false` leaves none, and on an
answer it ends the wait. `ygg run stop <run-id>` ends the process, and `ygg view status <run-id>` says whether one waits and until when. On
a system other than Linux no run waits.

`ygg run reject <run-id> <gate> --seen <code> --reason <text> --overrule <finding>[,<finding>]` sends the work back and overrules the
named findings with the reason. Each is an open finding of a reviewer in the loop the work goes back to: the loop
that gave up, or the loop that a gate inside a task runs again. The finding closes as `overruled`, with the reason as
its proof; the implementer is not given it, and the reviewer's repeat of it at the same location does not open it
again. The command is refused, and changes nothing, without `--reason`, with `--decisions`, when an id is not an open
finding of that loop, and when it is a finding of a check: words do not overrule a check. The ledger records
`finding_overruled` for each, with a note that a person did it. `ygg view status` lists such a finding on a line that starts
`overruled by a person:`, apart from those a check overruled, and `ygg run report` has a list of its own for them.

`ygg run retry <run-id> <task>` takes up again a task that a run gave up. The run must not be running; it may have ended
(exit code 5), stopped, failed or paused. `<task>` is the task's id as `ygg view status` prints it on a `blocked:` line. The
task, and each task that is blocked only because of it, is to do again, and the run goes on: it builds those tasks in
the plan's order and builds no done task again. `--reason` is one line for the task's implementer, which its
reviewers read as the operator's ruling: why the task is taken up again and what to do this time. The task's loop has its attempts again, with no finding open, and starts from
the leaf's `main`; what the given-up attempts did stays on `refs/ygg/<run>/blocked/<task>`. A run that had ended runs
its nodes after the tasks again (the grade, the retrospective), and what they wrote before is kept in the run folder
under `earlier/<n>/`. The command passes no stop: a run that waits at an approval point still waits there, and builds
the task after the task in hand. It is refused, and changes nothing, when the run is running, when the task is not
blocked, when the task is blocked only because a task it depends on is blocked (the message names the task to take
up), and when the run cannot be resumed, as after a realm changed. When it cannot tell whether a ygg works on the run,
it goes on with a run that has ended, whose lock it then takes, and refuses any other: `ygg run resume <run-id>`
continues that one when its lock is free, which can start paid sessions. The ledger records `task_retried`, and
`ygg view metrics` counts it as an intervention.

`factory.yaml` must set both budget caps, `per_run` and `per_day`, each with `tokens` and `turns`.
The factory ships no defaults, so a config without them runs nothing.
When the config has a `paid` endpoint with models, the caps also count dollars, and they count what the endpoint billed. The
cost figure of a Claude Code session is what it would cost on the API; the subscription charges nothing for it, so it does
not count against `usd`. `ygg view status` and `ygg view metrics` show both.

At the `ui` approval point a person reviews the prototypes of the UI design. `ygg run review <run-id> <gate>` serves the
review page on `127.0.0.1` only and prints its address, which holds the key that saves choices; it runs until
interrupted (Ctrl-C). The page shows every screen in light and dark at 390, 820 and 1280 pixels. Saving writes a
decisions file into the run's gate folder and approves nothing: then run `ygg run approve <run-id> <gate> --seen <code>` or
`ygg run reject <run-id> <gate> --seen <code>`, which read that file when given no `--decisions`, `--note` or `--reason`. A note or a
reason that says the opposite of the saved choices is refused; only a decisions file named with `--decisions`
overrides them. For an owner
on another device, `--export <file>` writes the page as one file; she downloads her decisions file from it, and the
operator gives it with `--decisions`.

`ygg graph` serves the run view: a read-only page that lists the runs of the project, and shows the run you pick as
its top, the decision it waits on, a map and a table of stages and tasks. It needs a `graphs` section in `factory.yaml`
or a project with runs. The page no longer shows a graph pack on its own: the graph editor it replaced is retired, so a
name or a folder that you give is checked (a pack with no graph is refused) and opens nothing. `--config` names the `factory.yaml` to read, `factory.yaml` in the current folder by default. `--project` names the
project whose runs the page lists, the current folder by default: the runs are the folders of `.factory/runs`, and those of its
copies in the work folder. When an id is in place and in a copy, the page shows the run in place, and `ygg graph` says so.
`--run <run-id>` names one of them, and the page opens on that run, on the map of the pack it pinned. A value that is
not a run id is refused in the words of `ygg view status`, `"ID" is not a run id`; a run that is not there is
refused with `no run ID in DIR`, and with the work folder that holds no copy of it either. For a run in a copy the page lists that copy's run alone. The server gives the list of the runs at `api/runs`, the view of one run at
`api/run?id=<run id>`, and the map of the pack a run pinned at `api/view?run=<run id>`, with no machine part, since the
run's pack was judged when the run started. The editor only reads: it never writes a file, and it asks git only for
the commit state of a pack, without taking a lock. A pack with a change that is not committed still opens, and the machine part says a run would
refuse it. A change to a pack shows the next time the page loads the pack. `factory.yaml` is read when the command
starts, so a change to it shows after the command is started again. The page serves on `127.0.0.1` only and prints its address, which holds a key:
give it to nobody. The address works on this machine only. Beside the pack's view, the server gives the text of a
node's prompt file at `api/prompt?pack=<name>&node=<node id or reviewer key>`, and, for a loop that takes its prompt
from the realm of the task's leaf, `&realm=<name>`; it reads a regular file of the pack or the realm of at most 1 MiB,
and refuses a link or a folder. The map opens as an overview. A stage is the work of one gate of the top level: from
the node its `reruns` sends the work back to, up to the gate, and on to the next stage. In `software` the stages are
`design`, `spec`, `ui` and `plan`. Each stage, and each foreach, fanout or loop of the top level that is in no stage,
is one box that says what it holds, such as `7 nodes: 1 loop, 4 gates`. A click or Enter on the box opens it, and the
button on the caption of an open stage or frame closes it again; an open stage is a dash-dot outline that moves no
box, and a frame inside it is open. The map has a row of controls above it, in three groups: **Legend** at the left; **−**, **+**, **Fit**, one level button and the scale in the middle; **File** at the right. The one level button says **Overview** while every stage and every frame in no stage is open, and a press closes them all; otherwise it says **Details**, and a press opens them all. It is hidden when there is nothing to open or close. With no map, as when the contract refuses the graph, only **File** shows. Fit looks pressed while it is on. **Fit** is
a toggle: while it is on, the map stays fitted to its area after a stage or a frame opens or closes, after the level button, after a panel or the legend opens or closes, after the window changes its
size, and when another pack or realm is shown; **−**, **+** and the mouse wheel turn it off, and so does a second press on **Fit**. The
page keeps whether Fit is on, as it keeps the mode, and with Fit off a pack opens at 100%. The wheel zooms the map around the pointer, one notch of 100 px being one step of **+** or **−**, stopping on 100% when a turn crosses it and between 25% and 200%; with Shift, or sideways, it scrolls sideways. Dragging the map moves it (a press that moves 4 px or less is a click), and the map shows no scroll bar. A realm
picked for the preview keeps what is open, and another pack starts closed. A node picked on the map shows its keys under the map, each with a sentence that says
what the key does: the role with the agent and the model `factory.yaml` gives it, each entry of the input with what it
stands for, and the prompt as a button that opens the prompt's text in the side panel, in place of the graph file.
**Legend**, in the map's row, opens a panel beside the start of the map that lists every shape and every line the map
draws, each with its name and one sentence; the page keeps whether it is open. The realm preview is a picker of the
realms of `realms.dir`, and the line under the top bar says what it is for. With a realm picked, a notice under that
line names each loop that takes its checks from the realm of the task's leaf, with the checks that realm gives it and a
button that picks the loop; when the graph has no such loop, the notice says that the preview changes only the machine
part of the verdict. The
editor runs until interrupted (Ctrl-C). The verdict has
two parts. The contract part says whether the pack follows the graph contract. The machine part says whether this
machine has what the graph names. What a person meets first is the pack's commit state and links, a prompt file that is
missing and a node that names no repo. After these come the steps that neither the graph nor `factory.yaml` gives an agent and a model, the sandbox section a grade
node needs, and the skills in the libraries. A pack can
pass both and a project may still refuse the graph, since a project's own checks run only in a run.

`ygg view metrics` reads a run's ledger, `run.json` and `score.json` and prints the figures of spec §10.2: tokens, turns and
cost (with what an adapter only estimated, and sessions that came back with tokens and no cost), the time the factory
worked with the approval waits and the stopped time taken out, the first-pass rate and the average attempts of the loops,
the reviewer veto rate, findings, interventions, blocked tasks, the hidden score and the escaped defects, and what the
routing indexes scored. A rate over nothing says `n/a`. It checks the ledger's hash chain first and refuses a ledger that
was changed. `first..last` lists every run of the project from one id to the other, with a total line. `--json` prints the
same figures for a tool: for one run, its experiment record. It writes nothing.
`--ledger FILE` reads a ledger file at any path in place of a run, with no project. It prints the two `ygg-cost:` lines,
the cap line with `--config` and the repair path lines. `--ledger` does not verify the ledger: it reads the file's lines as they are, with no hash-chain check.
A run id is still checked against the anchor in `run.json`, and a changed ledger is refused. `--repair-path` prints the
repair path verdict (raised, fixed, closed) for a run id. `--config` prints the per_run dollar cap. When the repair path
report is printed, exit 0 means a finding took the whole path, and 1 means no finding took the repair path, not that a node
failed; 2 is a refusal. Without `--ledger` and `--repair-path`, a plain run id exits 0 as before.

`ygg run record <run-id>` writes that record, `record.json` (`ygg.run-record/v1`), into the run's folder and prints its
path. Beside the metrics it holds the setup (each role's agent, model, CLI version and reasoning, and the hashes of the
graph, its prompts, the skills and the realms, as `run.json` kept them when the run read them), each task's estimated
size, attempts, findings by source and severity, and the lines it added (written by hand, tests and generated, from
`git diff --numstat` in its leaf), and the harness's health: the outputs refused, those of them that were a session
at its turn cap, and those repaired, by role and model, every `blocked` answer and note from the kept outputs, and the design's open questions that
no person answered. It is rebuilt from the ledger, `run.json` and the kept files, so it can be written again at any time.
A run that another ygg process is advancing has its record printed instead, and not written: that process writes
`record.json` when it stops.
Odin writes it too whenever a run ends (done, failed or stopped) and before a retrospective runs, and it holds the
retrospective's answer (`ygg.retro/v1`) once that node has given one.

The record of a library run (`--graph <library>/<graph>`) holds `process`: the graph, its version, the process's fingerprint, whether any
library was read from its folder as it is (`local`), and the parts and parameters, read from the run's process pack. A legacy run's record has none.

`ygg library pin <library> [<commit>]` moves the project's pin of a library, one of factory.yaml's `libraries`, to a commit its folder holds
(40 hex digits; default its `HEAD`), in a commit of `umbrella.yaml` alone, and prints the old commit and the new one (the old one is `none` for a
library never pinned). It refuses an `umbrella.yaml` with changes that are not committed. A run in flight does not read the pin again: it resumes on its process pack.

`ygg endpoint models <name>` asks an endpoint of `factory.yaml` for its list of models, and prints an entry for each, to paste into that file.
To set up a server of your own, write an entry such as `home` under `endpoints` first, with its `url`, such as `http://127.0.0.1:8080/v1`, and `paid: false`, each on its own line; then run `ygg endpoint models home`.
What the list does not say, such as the longest answer, is printed as missing: a key with no value stops the config until you write it. The context is what the server runs
with; a number that may be the most that a model's weights allow is only named beside it. The command sends no credential, follows no redirect, changes no file and costs nothing. `openrouter` can be
asked before the config has an entry for it. `claude` needs no models there.

`ygg layers check` checks the repository that holds the current folder against the layers above it: their rules, and the limits in their data
files, which a lower layer may only tighten. It prints a line for each problem and each warning, and last the chain, such as
`ygg layers: ok (0 warnings); chain: ouroboric > yggdrasil > odin`. The exit code is 0 with no problem, 1 with one, and 2 when it could not check
all. With `--children` it checks every repository below too, and `--parent <owner>/<repository>` names the one that must be the parent.
`ygg layers show` prints what binds the repository: the chain from the top, the rules of each layer, the merged data with the layer that set each
value, and the exceptions in force with their last day. It judges nothing: with a broken rule its exit code is 0, and its last line then names `ygg layers check`.
Both read no `factory.yaml` and change no file of the repository. They fetch the layers above with your git settings.

`ygg project init [<umbrella>]` writes a product's starter files: the runtime realm's `compose.yaml`, `Makefile`,
`.env.example`, `.gitignore` and `.devcontainer/devcontainer.json` at the umbrella's root (default the current
folder), and each leaf realm's `Containerfile` and `.dockerignore` in the leaf. It needs no run; it finds the realms the
umbrella pins in `factory.yaml`'s `realms.dir`. It writes only the files that are missing: `--replace` overwrites one
that differs only when git tracks it with no change to commit (an untracked, ignored or changed file is refused), and
`--dry-run` writes nothing. The umbrella's `.gitignore` is the exception, in every mode: it is merged by lines, never
replaced. The lines the realm's template lists that the product's `.gitignore` lacks (`.env`, `.data/`) are appended,
each once, after the product's own lines, which all stay; a missing `.gitignore` is created. It stages and commits
nothing, and prints one line per file (`wrote`, `kept`, `replaced`, `merged .gitignore (+2 lines)`, `would write`,
`would replace` or `would merge`); a second run prints `nothing to write`. Its exit codes are its own: 0 done, 1 refused (nothing written), 2 bad usage. A run's `init`
writes the same root files, with the same code, once it has created the leaves, and commits them.

`ygg run score <run-id> --score N --well TEXT --wrong TEXT [--task ID]` records your judgement of the run, or with `--task`
of one task of its plan (`ygg.judgement/v1`): a score from 0 to 10, and 1 to 16384 characters each on what went well and
what went wrong. Give it at any time, a run that stopped included. A new judgement replaces the last one of the same run
or task in `judgements.json`; the ledger keeps each as a `judged` line (`ygg.result` is the score, `ygg.task.id` the
task); `record.json` is rebuilt with the judgements. A task the plan does not have is refused, and so is a run that
another ygg process is advancing, because that process owns the ledger. A judgement the ledger took but
`judgements.json` could not is exit 1, and says so: scoring again would log it twice. The score of a run started
before typed boundaries changes nothing in its `run.json` but the ledger's anchor, so it stays a run `ygg run resume`
refuses.

`ygg view metrics --compare <runA> <runB>` prints what differed between two runs of one project (the factory build, the
config hash, the agent, model and effort of each step, or the agent and model of each role when a run is of an older `ygg`,
the realm versions, the mode, the graph) and the deltas, B minus A.
Runs of another brief, task version, suite or mode are marked as not comparable, with the reason, and the deltas are
still printed. A comparable pair names the metrics that improved and the ones that got worse, and says whether the
hidden score held: a factory change counts only if it did (design doc §2.3, criterion 7). A pair that is not comparable
gets no verdict: it prints `verdict: not judged: the runs are not comparable` instead.

`ygg run report <run-id>` writes `report.md` into the run's folder: the tasks the run gave up first, the metrics, every
intervention with its note, the loops that gave up, each finding a dispute overruled with both sides, and, apart
from them, each finding a person overruled with the reason. It names the
ledger line it was read from, and the same run always gives the same bytes. Text an agent wrote is quoted, so it cannot
open a heading or end a block. `--commit` also commits a copy as `docs/runs/<run-id>.md`, because a project ignores `.factory/`. For a run in a copy `--commit`
is refused for now, since the commit would be one of that copy: the refusal names the report and where to put it.

`ygg view status <run-id> --watch` prints the status again every `--interval` (2 seconds by default) while a process holds the
run, with a `now:` line that names the node that is running, its attempt and how long it has run, and the cost so far.
It stops when the run stops running, or at once for a run that no process holds. The live view reads a ledger that is
being written and does not check its chain: `ygg view metrics` is the evidence.

`ygg init` is the first-run command. It asks for the work folder (where runs, model weights and grading suites live; an absolute path,
a path relative to the current folder, or one that starts with `~/`; `config.yaml` always holds the absolute one), shows the Podman socket that `podman info` names and waits for a yes, and then writes `config.yaml`
(`folder: <path>`) in the config folder, makes the work folder, and writes a factory.yaml that names the socket.
Then it installs the devcontainer CLI 0.89.0 with npm into `<work folder>/dc`, where the umbrella's `ygg-engine.sh` looks
for it, unless that version is already there; if npm is missing or fails, the config stays, the exit is 1 and the
command is printed, and a second `ygg init` tries again. It writes nothing before the last answer, never overwrites a file (a second run says "already set up"), and does not start
the engine. `--folder` and `--engine` together ask nothing; `--yes` takes the socket Podman names (it still needs `--folder`).
The config folder is `$YGG_HOME`, else `~/.ygg`, and holds `config.yaml`, `workspaces.yaml`, `projects.yaml`, the dashboard
key and index and the operator's model list and credentials file. The XDG variables are not read for it. A `YGG_HOME` that is not
an absolute path is refused. One file set is outside the config folder: the spend journal, which the daily caps read. It is in
the folder `budget.journal` of `factory.yaml` names, else `$XDG_STATE_HOME/ygg/spend`, else `~/.local/state/ygg/spend`. That folder also has `endpoint-marks.key`, with which a resume sees that an endpoint has another address, since no run records one. `YGG_HOME`
does not move it, on purpose: a run with another `YGG_HOME` still counts against the same daily caps. To move to another
machine, copy that folder with the config folder, or the day's spend starts at zero there.

`ygg doctor` checks the machine and the project, and prints one line per finding. It has three sections, each with a flag: `ygg doctor --host` checks the engine, the devcontainer CLI, git (2.38 or later), subuid and cgroups, and says how many copies of projects the work folder holds, their size, and which folders there a killed `ygg` left behind (nothing changed in them for a day), each with the `rm -r` that removes it, or are damaged, with none (in `runs/` it names only folders whose name is a run id, and one in `push/` whose name `ygg run push` did not give has no command); `ygg doctor --gpu` checks the GPU toolkit, the CDI spec and a CUDA container; `--project <dir>` checks the project's config, endpoints, tree, realms, graphs, budget and grader, and the leftovers of runs, the project being the one the current folder is in by default. The flags combine. With no flag it runs all three, the GPU's only where `ygg models` has a list of models, and a section that cannot run shows as `SKIP  <section>: skipped: <why>`; a section whose flag was named and cannot run is an `ERROR` and exit 2. Exit codes: 0 no error, 1 an error found, 2 the command or a named section cannot run. `ygg doctor --root <dir>` checks a tree without a project. The command is read-only: it reports the leftovers of a killed `ygg` (containers, networks, empty pods, socket folders, processes) and names `ygg run clean`, which removes them. Of each endpoint it asks the list of models, with no credential and at no cost, and warns when an entry says more than the server does, or when a model's name there is the path of a file, which the ledger would show. When a role needs a gateway, it warns of a realm that opens the host of an endpoint, and of an `XDG_RUNTIME_DIR` that cannot hold the socket to a server on this machine: a run is refused for both. Of the gateways, which hold the endpoints' credentials outside the sandboxes, it says whether the image that `ygg sandbox build` builds is there, when an endpoint of any kind could serve a role.

ygg run clean removes those leftovers: the processes, containers and empty pods that a killed `ygg` left, the runs' sandboxes, and the gateway containers, their networks and the socket folders (in that of `XDG_RUNTIME_DIR`) of runs that no `ygg` works on (a gateway that still runs is left, and named). `--project <dir>` or `--workspace <name>` chooses what it looks at (the project the current folder is in by default; a workspace's projects from the run index, a run in a copy under the project that it is a copy of, each with the config of its newest run, else with the project's `factory.yaml`, taken as `ygg run` takes one that it finds: a project whose config is not taken is skipped, with the reason and the command that names the file). It prints the plan, one line per leftover, and changes nothing unless `--apply` is given. A run that is live is skipped and said so, and so is one whose id a live run has in another place, in a copy or in place, since a container names the id alone. When it cannot tell whether a run is live, it names the run and removes nothing (exit code 2). Exit codes: 0 done or nothing to do, 1 a removal failed, 2 refused or bad usage, 3 needs `--apply`.

The sandbox engine of the factory is Odin's own, whatever the operator's shell holds: `ygg` sets `CONTAINER_HOST` from `sandbox.engine` of `factory.yaml`, unsets `CONTAINER_CONNECTION` and `DOCKER_HOST`, points `DOCKER_CONFIG` and `REGISTRY_AUTH_FILE` at empty files in the work folder (`empty-docker/config.json` and `empty-auth.json`, so no login of the operator's reaches a pull), and puts the devcontainer CLI that `ygg init` installed first on `PATH`.

`ygg models` runs the local model server, with the model list at `--models <file>` (the operator's list in the config folder by default) and the weights and state under `--folder <dir>` (the work folder by default). ygg models setup is the first step: it picks the model, checks the GPU, and when the GPU needs a step that takes root it prints the sudo command and waits for a yes (`--yes` answers it); it then fetches the weights into `--weights` and keeps the server's state in `--state`. `start` and `stop` start and stop the server, `status` says whether it runs and what it has loaded, `load <name>` loads a model, `ygg models template <name>` prints the server's config for a model of the list, and `clean` removes the state and, with `--weights`, the weights too (`--state` names the state alone). The advanced subcommands (`preset`, `server`, `sources`, `image`, `build`) make the pieces the other ones use.

`ygg run report --redact [<run-id>]` writes evidence of a run that is safe to paste, to standard output or to `--output <file>`: the status, with `--config` the doctor, and the ledger events that tell what happened. It replaces the value of an environment variable whose name has TOKEN, KEY, SECRET, PASSWORD or CREDENTIAL in it, and the shape of a known token, with `[REDACTED]`. It hides the credentials of every config that the run used too. When it cannot know them all, it says so: the last config that the run used, when it lies inside a project and changed since or is gone, is a refusal unless `--config` names a copy of it, and any other that changed or is gone is a warning, as is an earlier one whose credential command fails. Without a run id it takes the project's newest run, in place or in a copy.

ygg project sync fast-forwards the leaves of a project to `origin/main`. It acts on the tree `--project` names (default the project the current folder is in) and on nothing outside it. A leaf that is not checked out is initialised; a clean leaf on `main` behind `origin/main` is fast-forwarded; a detached leaf on a commit of `origin/main` gets a local `main` at `origin/main`. A leaf with uncommitted changes, on another branch, with local commits `origin/main` lacks, or detached off `origin/main` is printed as `SKIPPED <path>: <reason>` and left as it was, and the exit is 1. `--depth <n>` (1 or more) stops at that many levels of leaves; `--dry-run` fetches and prints `would ...` lines and moves no checkout. It never pushes, resets or switches a branch away from work. Exit codes: 0 none skipped, 1 one or more skipped, 2 bad usage or not a git repository.

`ygg view board` shows the project's tasks by column, as a terminal board: Ready, In progress, Verifying, Blocked, Needs you
and Done, in the plan's order, each with its leaf and, for a blocked task or one that needs you, the reason. It shows
the tasks of the newest run that has any, and those of each older run that is not done, in place or in a copy, each with its run (and its folder, when an id is in place and in a copy). It reads
`.factory/features.json` and the runs' `run.json`, and writes nothing. `ygg view board --all` shows the board of every project
in the operator's local list, `projects.yaml` in the config folder (`$YGG_HOME`, else `~/.ygg`), or the file
`--projects` names: `projects:` and a list of absolute paths. A path that is not a project umbrella, or one project whose board cannot be read, refuses the whole list.
`--projects` without `--all` is refused.

`ygg backlog` works on the items of the project's tracker through the adapter program that factory.yaml names; it is not `ygg view board`, which shows a run's own tasks. `ygg backlog list` shows the items in the stages triage, ready, active and review, or the stages `--stage` names (repeat it), one `<key>`, stage, state and title per line, tab-separated; an item whose state the stage map does not name is left out and counted on standard error. When the adapter says it left items out (`left_out` above 0 in its answer), `ygg backlog list` also says so on standard error, on a line of its own: `the adapter left out <n> items`. `ygg backlog get <key>` shows one item, its body indented by two spaces. `--json` prints the items with their `stage`. It writes no file in the project.

An approval at a `guardrail-change` stop covers the guarded change that the stop showed; when that has changed by the time
`ygg` lands, moves or publishes it, or puts it into a repository that init makes or fills, the run stops again and shows the new one. The stop gives the `git diff` command that shows the
change. A check that writes a guarded generated file with other content each time stops the move each time. A run that an older `ygg` stopped there has no record of
what it showed, and stops once more after the approval. When `ygg run approve` refuses such an older stop because "the
leaf changed while the run waited", and nobody changed the leaf, start a new run.

`ygg run start --item <key>` starts a run from a `ready` item of the project's tracker; naming the item is the approval to start. `--brief` with it adds the operator's notes to the brief, and the item's key is the run's reference. The run keeps the item as `item.json` and records its hash in the ledger. It comments on the item at four moments, `started`, `needs you`, `delivered` and `ended: given up`, in one comment edited in place, and moves the item to `active`, `review` and `ready` only when the tracker's `moves` is on. An update the tracker cannot take is kept in `tracker-pending.json` and sent at the next `ygg run` command on the run, or by hand with `ygg backlog update`. The comments of a private project to a public tracker, or to one that does not say, hold only the moment and the run's id. Odin opens no pull request: a run that ends done sends `delivered`, and a person moves the item to `done` with `ygg backlog update <key> --stage done` after the merge.

ygg dashboard workspace keeps the operator's list of workspaces of the run dashboard, `workspaces.yaml` in the config folder (`$YGG_HOME`, else
`~/.ygg`): `workspaces:` and a list of `name` and absolute `dir`. `add <name> <dir>` makes the folder,
adds the entry and writes `<dir>/factory.yaml` from an example with `workspace: <name>` (placeholder roles and caps, no
credential); when the folder already holds a `factory.yaml` it is left as it is, and the command prints the line `workspace: <name>`
to add to it. A name is lower case letters, digits and `-`, starting with a letter, 32 characters at most, never `a` or `api`,
and never `unassigned`, the dashboard's name for the runs of no workspace.
`list` prints `NAME<TAB>DIR`, and a control character or a direction mark in DIR is shown escaped, such as `\u202e`; `remove` drops the entry and the workspace's lines of the run index, and deletes no folder.
A refusal exits 2 and writes nothing. When `remove` has dropped the entry but cannot rewrite the index, it warns on
standard error and exits 0: the lines stay, and no page shows them while the list holds no workspace of that name.

`ygg run start` adds the run to the run index, `index.jsonl` in the same folder: one JSON line when the run starts (also when it
fails after it started, never when it is refused) and one when it ends done, failed or paused by the quota (never at a
stop at an approval point; the command that takes it on from there adds the end line). Each line names the run, its
folder, its workspace, its graph, the first line of its brief, the project's `owner`, the base names of the project's
and its parent umbrella's git `origin` (each empty when it cannot be read) and the one leaf the run changed. For a run that
works in a copy, `project` names your project, and these names are read there. The
workspace of a run is `--workspace <name>`, else the config's `workspace:`, else none; a name that is not in
`ygg dashboard workspace list`, or `unassigned`, is refused (exit 2) before the run starts. `--disposable-clone` says the run's
project is a clone made for the run (a script that makes one passes it): the run then works in that clone, in place, with no copy
and no delivery, and the lines of the run carry `"disposable": true`, and
`ygg dashboard workspace reindex` never writes it. A line that cannot be written, or whose lock another process holds for more than 2 seconds,
is a warning on standard error and changes no exit code. `ygg dashboard workspace reindex <name> [--root <dir>]` scans the folder (default the
workspace's) to a depth of 4 for `.factory/runs/<id>/run.json` and adds a start line, in that workspace, for each run
the index does not hold; it deletes and marks nothing, and prints how many it added. A run in a copy whose `copy.json` cannot be
read is a warning, and gets no line. With a `config.yaml` that cannot be read, the command is refused.

ygg dashboard serve serves the run dashboard on 127.0.0.1, port 8787 by default (`--port 0` takes a free one), until it is
interrupted, and prints its address once it serves: `http://127.0.0.1:<port>/g/<key>/`. The key is
`dashboard.key` in the same folder, 32 hex characters made when the file is missing, so the address is the same after
a restart; give it to nobody. The landing page lists the workspaces, each with its running and total runs, and leads to
`<workspace>/runs/`, the run page of `ygg graph` over the runs the index holds for that workspace, with Approve and
Reject; `unassigned/runs/` lists the runs of no workspace. The pages read the list and the index again for each
request. A port that is in use exits 1 with the reason. `ygg dashboard url` prints the address without serving, and
`ygg dashboard rotate-key` writes a new key and prints the new address; a dashboard that is running keeps the old key
until it restarts.

`ygg run rm` cleans old runs of the run index, at one of three levels: `forget` takes the run's lines out of the
index, `run` (the default) also stops the containers its sandbox left and removes its folder
`<project>/.factory/runs/<id>`, and `clone` also removes the project, when the index marks it a disposable clone
(`ygg run start --disposable-clone`), with the work folder around it when nothing else is in it but `brief.md`, `run.txt`,
`prs.txt`, `pr-*.md` and `umbrella-pr.txt`. Runs are named by id, looked up in the index; an id that two projects hold
is refused until `--project <dir>` names the one. Or they are selected by `--older-than` (the last update in the run's
`run.json`, such as `36h` or `7d`), `--state` (a state word of the run list: `running`, `interrupted`, `unknown`,
`stopped`, `failed`, `paused` or `done`), `--workspace` (`unassigned` for the runs of none) and `--project`; together
they select the runs that match each. Level `clone` is refused while a leaf of the clone keeps work that a task gave up (`refs/ygg/<run>/blocked/`,
`refs/ygg/<run>/disputed/`) and that is not on its `origin/main`, or while the
clone's tree cannot be read; at level `run` those refs stay in the project. `--project` takes the project's runs in place and those in copies. A run in a copy goes
at levels `run` and `clone` with its whole copy, `<work>/runs/<id>`, and everything in it, as the plan says. It is
refused without `--discard-unpushed` when the copy holds what is nowhere else, and the message lists all of it by
repository: work that was not delivered (`ygg run resume <run-id>` delivers it), commits that no branch, tag or remote-tracking ref
of your repositories and no recorded push holds (with the refs of the copy that lead to them), documents and pins of the project, files that
are changed or not in git, files in the folder of a submodule that `ygg` did not check out, and linked working trees. Files that git
ignores and the run's own records do not count. A commit that only a detached `HEAD`, a stash, a bisect or a reflog of yours holds
counts as nowhere else.

A commit whose branch you deleted after a **squash merge** is held when your default branch has all its changes, now or at an
earlier commit of that branch, also when the branch was changed since. The plan names that earlier commit, and says that the
run's own commits go. `ygg` asks the local branch or the one that you last fetched from `origin`, whichever is newer. When the two have diverged
it asks both: merge `origin/main` into `main`, or rebase `main` on it, and try again. It does not ask `origin` itself, so it does not
see a revert there that you have not fetched.

The copy stays, with the reason in the message, when after the merge:

- a file of the change got back a content or a mode that it had before, as after a revert, also in a side branch, and also when it was changed again later;
- such a file was deleted or renamed, or you had renamed it before the merge and changed it since;
- you merged a side branch and solved the conflict with that branch's file.

It stays too when only a part of the change was merged, when more than 1000 later commits changed the same files, when the
looks through the history of your branches took more than 10 seconds in all, when your own repository lacks a file of the change,
when a commit of the run added a file that a later one took away and its content is in no file any more, and when `ygg` cannot tell.

**The copy goes all the same,** and what was taken back is then only in the history of your branch, when:

- a part of the change inside a file was taken back;
- one commit took a file back and edited it too;
- you squash-merged or rebased an older side branch and solved the conflict with that branch's file. Git keeps no trace of the merge then, so it looks like an edit.

A repository that the run created has no default branch that `ygg` knows of once it has an address, until a push is recorded or
`git remote set-head origin --auto` asks for it. A rebase or a merge in the copy that has not ended keeps the copy.
`ygg` does not name a commit that only a reflog of the copy holds, a repository inside the copy that git ignores, a file of your own under
`.factory/`, or a changed file mode where `core.fileMode` is off: take out what you want of these first. An earlier version of a file, which
a later commit of the run changed or took back, goes with the commits and is not named. What `ygg` cannot tell keeps the copy too. It is refused, with that flag too, when it is not certain that the folder is that run's copy in the work folder
of `config.yaml`, when a link stands in place of it, `runs/`, the project's copy or `copy.json`, or when the copy holds
another run or a bump, or a `ygg` works in it, or when anything but the project's copy and `copy.json` lies in `<work>/runs/<id>`. A removal of a copy that stops halfway
says what to do: the same command with `--discard-unpushed` then ends it. No folder that something is mounted in is removed at any level: unmount it first. None is removed in part either: a folder in it that you may not empty, such as one that
a container's user owns, refuses the run at levels `run` and `clone`, and the message names those folders. It gives the `podman unshare rm -rf` that removes them only once no container of the run is left on its engine: until then it says how to stop them (`ygg run clean`), and with `--no-containers`, or in the dashboard, nobody looks. Where `ygg` could not look into a folder outside `.factory/`, the message says so and gives the command that lists it first, as it can hold work that is nowhere else. A path with a character that does not show gets no command: remove that folder by hand. Run the same command again after it. A run those flags cannot judge, whose `run.json` cannot be read or has no last
update, is listed as skipped and not selected. The command prints the plan first, one line a run with its decision
and the bytes that would go, and changes nothing unless `--apply` is given: without it, it exits 3; `--dry-run` changes
nothing, with `--apply` too, and exits 0 when the plan can go, 2 when a run is refused. `--yes` is not a flag of `ygg run rm`: `ygg run rm <run-id> --yes` is refused as an unknown flag, removes nothing and exits 2.
A run that is running (ygg has no command that stops one: wait for it to end or stop its process), that landed a
commit no pull request holds (`prs.txt` of a disposable clone's work folder does not name it and it is not on the
leaf's `origin/main`; levels `run` and `clone`, unless `--discard-unpushed`), a `clone` of a project with no marker or
that holds a run not named, a `clone` whose leaves `ygg-run-prs.sh` pushed (`prs.txt` is not empty) before its phase 2
opened the umbrella's pull request from the clone's documents (`umbrella-pr.txt` missing or empty; unless
`--discard-unpushed`), and an id the index does not hold are refused with the way out, and nothing is removed while one
is, unless `--skip-refused`. At levels `run` and `clone` the containers are stopped through the sandbox engine of
`--config`, as ygg run clean --apply stops them, before the folder goes, since the folder is what ties a container to its run. That sweep is the one ygg run clean uses: it stops the leftover containers of every stopped run of the
project, not only those of the runs named. It finds a run's containers by the run's id alone, so a run whose id another
run folder of the index holds too, in any project (an experiment's cells keep the frozen run's id), could have its
containers stopped by a clean of the other: until the sandbox's labels name the project, levels `run` and `clone`
refuse a project that holds a run of such an id (stopping the other run lifts nothing: use `--no-containers`, or
forget the other folder first with `ygg run rm <id> --project <its project> --level forget`), and a run whose lock
cannot be read (no `/proc/locks`: the sweep cannot tell a live run from a stopped one). On a filesystem whose device numbers in `/proc/locks` differ from those stat gives, such as a btrfs subvolume, ygg finds the lock's holder by the lock file, which names the process that took the lock last and when that process started, or else through the process that has the lock file open. The config each run recorded (`config_path` of its `run.json`) must name
the same sandbox engine as `--config`, by another path too; a run whose recorded config is not known, does not load or
names another engine is refused, naming `--config <the recorded config>`. Without `--config` it is the config that the runs recorded, the first
that can be used, so the command works from any folder, and `factory.yaml` of the current folder when none can; it prints the engine's address with the config's path. A config that you did not name and that lies inside a project, recorded or of the current folder, counts only with the bytes that a run recorded, also when it is committed: else name one with `--config`. A `--config` file with the recorded bytes stands for it. A config that is not there, does not load or
has no `sandbox:` section is refused (exit 2), with the ways out: `--config` naming one with a sandbox engine, or
`--no-containers`, which removes the folders and leaves their containers (the plan says so), and lifts the check of a
twin id and of the engine, not that of a lock that cannot be read; `--level forget` needs neither. Every id and path it prints with a control character in it is quoted. It never follows a
symlink: one in what goes, such as those that a package manager puts in `node_modules/.bin`, goes as a link, and what it leads to stays. One in the place of a
folder on the way to the run, or of a file or folder directly in the run's folder, refuses the run at levels `run` and `clone`. Nothing makes it run on its own. Exit codes: 0 done, 1 a removal failed, or a run changed between the plan
and the removal (a lock taken, a run that moved; nothing of its project is removed), 2 refused or bad usage, 3 needs `--apply`.

The dashboard asks the same engine: `<workspace>/runs/api/clean-plan?id=<run>&level=<level>[&discard_unpushed=true]`
answers the plan of one run of that workspace (`decision`, `reason`, `bytes`, `level`, and for a run in a copy `copy`, the folder that goes whole, and `notes`, the lines on squash-merged commits that go), asked with every run of the
index so that a run of another workspace with the same id refuses it, and changes nothing, and a POST
of exactly `{id, level, discard_unpushed}` to `<workspace>/runs/api/clean` starts `ygg run rm <run> --level <level>
--apply [--discard-unpushed] --project <its project> [--config <file>]` in a process of its own and answers 202; one
process at a time for a run. At levels `run` and `clone` the process gets `--config` with the `factory.yaml` of the
workspace's folder, and only when the run's `run.json` says it ran with that file and it loads with a `sandbox:`
section; otherwise (another config, none recorded, a run of no workspace) the dashboard refuses those levels and names
the command to run in a shell, with the config the run recorded. What the process prints goes to
`clean-logs/<run>.log` of the config folder, outside anything a clean removes, begun again by each clean of the run
and ended with how the process ended (`exit 0`, `exit <n>`, or `start failed: ...`); `<workspace>/runs/api/clean-log?id=<run>`
gives its last 16 KiB, `{log}`, to the workspace the clean was started from. The run page reads it until the clean
has ended, after the run left the list too (a clone may still be going), and a clean that did not end with `exit 0`
leaves a note in the list with the error it printed.

`ygg bridge` is the factory's side of the Harbor bridge (`bench/harbor`). The Harbor adapter starts it and sends the brief
on standard input as one JSON line. It makes a scratch project (and names its folder on standard error), runs the graph on the brief, reports the cost
so far (`spend`), copies the committed product to the task environment's working folder through the adapter
(`upload_dir`), asks for a self-check (`selfcheck`) and says `done`. Standard output carries the bridge and nothing else; the run's own output goes to standard
error. A Harbor run has no one to approve a gate: a run that stops is handed over as it is, and the exit code is the
run's. The config's `budget.per_run.usd` must not be above the task's budget when a role bills per token.

`ygg project deps bump` runs the package manager and the checks in the sandbox of `factory.yaml`. Without a `sandbox:`
section it refuses (exit 2) unless you pass `--host`, which runs the bump on the host with the full network and
your user id, and records that in the first line of the bump's ledger. With a sandbox section `--host` has no effect.

ygg project guardrails lists the guarded paths of each repository of the project, the root first and then each checked-out leaf, in the tree `--project` names (default the project the current folder is in), and in nothing outside it.
A `guardrails.yaml` guards files of its own repository only. A pattern such as `products/shop/**` guards the pointer of the repository `products/shop` at most, and nothing inside it: write that pattern in the `guardrails.yaml` of the shop. The command warns of such a pattern on standard error, and the warning alone does not change its exit code.
The last lines of each repository are the built-in entries. A run that would add, change or delete one of these stops at `guardrail-change` until a person approves, with or without a `guardrails.yaml`, and no list can take one off:

- a file named `factory.yaml`, in any folder of any repository;
- anything in `.ygg/guardrails/`, or a link or a file that stands in the place of that folder or of `.ygg`: it says where the repository sits in the layers. The template of a repository that a run creates counts too;
- `.pre-commit-config.yaml` at the top of a repository that holds a `.ygg/guardrails/hierarchy.yaml`: its hook checks the layers.

Upper and lower case do not count in these names.

`ygg run` takes the nearest folder, at or above the current one, that holds a project file, `umbrella.yaml`: from a
product in a company's tree it takes the product, not the company. `--project` names the project's own folder, and one
that holds no project file is refused. A project file that is there and cannot be read is refused by its name, and no
folder above it is tried. Before anything else happens it prints which project it took, `project: <path>`, the branch and the
commit that the run starts from, `branch: <name>` and `start: <commit>`, the config, and the id of the run, `run: <run-id>`. With no `--config` it reads `factory.yaml` in the current folder, else the one in
the work folder that `config.yaml` names, and it prints which file it read, `config: <path>`. A `factory.yaml` in the
current folder that cannot be read or is not valid is refused, and the other is not tried; with neither file, the
refusal names both paths. A `--config` that is given is the only file tried. A `factory.yaml` that is found
with no `--config` and lies in a project, in its own repository or in a leaf's, is used only when it is committed and
unchanged: its bytes are those at `HEAD`, whatever the index says, and `HEAD` is not on a run's branch, `ygg/<run-id>`,
where a stopped run leaves a leaf. A symbolic link is not used either. The refusal gives the path and the reason, and for
a run's branch its name: switch back, or name the file with `--config`. The bytes are compared as they are, so a file
that `core.autocrlf` rewrote at the checkout is refused too: name it with `--config`. A file that `--config` names and the work folder's
are used as they are. A command that goes on with a run (`resume`, `approve`, `reject`, `retry`, `grade`) reads the config
that the run recorded. When that file lies in a project and has changed since, the command is refused before it does
anything: put the file back, or name it with `--config`, and the run records the file you name. A run that is done
keeps its own config on record, and `grade` adds the one that it read. The other commands still take the
current folder for `--project`, unless they say otherwise, and `factory.yaml` in it for `--config`.

`ygg run` works in a copy of its own, `runs/<run-id>/` in the work folder that `config.yaml` names. Your checkout stays as it is: no
branch of it is switched, no file of it changes, and no container is given it. The run starts from the head of the project's default
branch, or from the commit, branch or tag that `--from` names, with each leaf at its pin there. What that leaves out, such as files
that you have not committed, or the commits of another branch that you are on, is said in a warning before the first session, with what brings them in. A graph that is not there or a role that the config lacks is
refused before the copy is made, and a start that is refused or interrupted later removes the copy again. After a `ygg` that was killed while it copied, `ygg view status <run-id>` says whether the folder may be deleted. When the run is done, its work is on the branch
`ygg/<run-id>` in each of your repositories that it changed. When one of them cannot take it, `ygg` exits with 1, the work stays in the copy, and
`ygg run resume <run-id>` delivers it. A run that stopped, paused or failed delivers nothing, and `ygg` says where its copy is.

After `ygg` was killed, what the session wrote is in the copy until `ygg run resume <run-id>`. In a run with a sandbox the resume
discards the files that were not committed and does not save them, since no scan has seen them, and keeps the commits under
`refs/ygg/<run-id>/discarded/` in the copy. In a run with no sandbox the files are kept there too. The text after a failure says which holds.

Two runs of one project can go on at once, each in its own copy. They share the caps of a day. A cap can be passed by
what the sessions that already run may still cost, and one run can have several open.

A command that takes one run id works from any folder: `ygg run resume`, `approve`, `reject`, `retry`, `review`, `grade`,
`score`, `record` and `report`, `ygg view status` and `metrics`, `ygg graph --run`, and the rename. It looks for a copy of
the run in `runs/<run-id>/` of the work folder first, then for a run in place in a project at or above the
current folder. A run can write a project and a run of its own into its leaf, so when two projects there hold the id, none is
taken: the refusal names both, and gives the command with `--project` for each. A work folder with a `%`, a `$` or a `:` in its path is refused, since Docker Compose does not take it for a name, and so is one that is not there. A copy whose run never began is named by `resume`, `status` and `rm`, with its folder, which may be deleted when it holds no work and nothing in it changed in the last hour.
The commands that take a project's runs together (`ygg view metrics <first>..<last>`,
`ygg view board`, `ygg run clean` and `ygg run rm` with `--project`, `ygg run report --redact` with no id, `ygg graph` and `ygg doctor`)
read those in place and those of every copy of the project, in the order of their ids; a `copy.json` that cannot be read is
a warning with its path, and hides no other run. When an id is in place and in a copy, the range and the board show the folder of each. With `--project`, a run in place in that folder comes first, then a copy
whose project it is; a copy of another project is refused, with the project it is of. A run in neither place is refused
with both. With no `config.yaml` only the run in place is looked for. The rename finds a run that is in neither place through the run index, and says when the index does not hold the run it renamed.
When `--project` named a run in place, the commands that `ygg` prints for it, also in its gate files, have `--project` too.
A run that is done and whose work is not in your repositories yet is finished with `ygg run resume <run-id>`. That puts the
work on the branch `ygg/<run-id>` in each of them and starts no session. It needs the copy and your repositories alone, so it works when the
config, the graph or a realm changed or is gone. It prints a line for each repository, those that did not get the work first, with the
reason: put that right and run the command again. The work stays in the copy meanwhile, and `ygg` says that nothing is lost when it
could read all of it there. A repository that has the work from an earlier delivery, and whose branch you removed or built on since, is
`delivered before … not touched now`. It sends no update of the tracker, since it reads no config: it keeps the one that says `delivered`, and names the command that sends it, `ygg run report <run-id>`. `ygg view status` says
`done, not delivered (ygg run resume <run-id>)` for such a run, with a line `delivery:` for each reason, `ygg doctor` warns of it, and
the list of the page shows it under "Needs you" with the command (`undelivered` in the data). A run that is done and delivered has nothing to resume.
In a project with private and public repositories the plan gate says which files of a private one a session that writes a public one reads. When the
project itself is public, the gates also say which documents of the run name a private repository. A name that the project's own `umbrella.yaml` shows already gets one short line.
`ygg` refuses none of it: approve to go on, or reject to have it changed, with a reason that has no private name in it.
What a session read of a private repository can end up in the code, the tests and the documents that it writes, and `ygg` cannot tell that: look at the change before you push it.
The documents are committed in the run's copy, some of them before the plan gate, and are in no public repository before you push. A push takes every commit of
the branch, also one that a rejection replaced: to keep a name out then, start a new run, or rewrite the branch of the project before you push it.
`ygg view status` has the same on lines `private:`, also for a run that nobody watched.
`ygg run report` and the end of a delivery warn of a report and of a `spec.md` that name a private repository.
`ygg view status` prints the operator's project (`project:`) and the folder of the run's records (`folder:`), which
`ygg run report --redact` leaves out.

`ygg run push <run-id>` pushes the branch `ygg/<run-id>` of each repository that the run changed, the leaves first and the project last. It is
for you to run, in your own terminal: the push has your own git settings, credential helper and ssh, and it can ask for a password there. No other
command of `ygg` pushes. It works for a run that is done, and for one that waits and has delivered a part of its work. The push goes from your own
repository to its remote `origin`, or to its only remote when there is no `origin`. A leaf that is not checked out is pushed from a repository that
`ygg` makes for it in `push/` of the work folder and removes, to the address in `.gitmodules` at the commit that the run started from (a setting that
your git config has for a folder alone, by `includeIf`, does not count there). Nothing is forced, no other branch and no tag goes, and no hook of
yours or of the run's copy runs; when a remote is a folder on your machine, its own hooks run there. A setting in `GIT_CONFIG_COUNT` or
`GIT_CONFIG_PARAMETERS` does not count: a credential helper belongs in a config file. `ygg` says what goes where before each push, passes on
what git and the remote say after `git says:`, and prints one line for each repository. Run again, it pushes what is left; what arrived is
`already pushed`, also when the branch is gone from the remote. The exit code is 1 when something was not pushed, and its line says what to do: a
remote that refused, a repository that did not get the work yet, a branch that you moved or removed. The others are pushed all the same. A
repository that the run created is not pushed yet, and neither is a project whose branch points at one, since nobody else could get it: the
lines have the commands to do it by hand. While the run is not done, a last line says that what it lands later needs another push. A push is refused with 2 for a run in place, for a run of which nothing was delivered, and when the run, or a
run in place that the project still has the records of, had a session with no sandbox, also when it had one before or after: such a run could write to any folder of yours. The refusal then has the `git push` commands
to give yourself, once you have looked.

Three things to know of a push:

- The address in a line of `ygg` is the one of the remote. A `pushInsteadOf` or `insteadOf` in your git config can send the push elsewhere: the line
  `git says: To …` has the address that git used.
- Git LFS uploads its files in a `pre-push` hook, which is off here. In a repository with LFS, run `git lfs push <remote> ygg/<run-id>` there yourself.
- A `kill` of `ygg` while git asks for a password can leave the terminal without echo: `stty sane` brings it back.

`--project` names a project umbrella. A project is usually its own tree, its `umbrella.yaml` setting
`root: true`; inside a company umbrella, every umbrella above it lists the one below, up to the one
that sets `root: true`. A run works on its
own branch, `ygg/<run-id>`, in each leaf its graph names, and commits a checkpoint after every node.
`--graph` names a graph pack, from `graphs.dir` in `factory.yaml` or as a path; the first run pins it in
`umbrella.yaml`, and each leaf's realm comes from its own pin. A leaf the project lacks is created from the
template of its realm. `ygg doctor --root <dir>` checks a tree without a project.

A project may list projects of its own, as a company lists its products, and a run of the company can change repositories
of each of them. Name a repository by its path from the company, such as `products/shop/repos/api`.

- Check out every project that is listed: `git submodule update --init --recursive`.
- What the project's `umbrella.yaml` says of a repository counts for it: its realm, what it consumes and its services. The
  checks before a pointer moves (`acceptance`) run on that project alone, with its own repositories.
- The run delivers a branch in each repository that it changed. It delivers no pointer: after the merge you move the one of
  the shop, and then the one of the company.
- A graph that commits generated indexes with a move, that has a `pointer-contract` gate, or that runs scenarios at a move
  takes no task in a project that the company lists. The run says so when it starts, with the reason. A plan that has such a
  task all the same stops before its first task.
- With `--disposable-clone` such a company is refused, since that run delivers nothing.

## Docs

- Architecture: [docs/architecture.md](docs/architecture.md)
- Engineering spec: <https://github.com/ouroboric-dev/yggdrasil/blob/main/docs/2-engineering/specs/2026-10-11-yggdrasil-v0-spec.md>

## Contributing

Run `uvx pre-commit install` once after cloning, so `gitleaks` checks each commit for secrets.

## Licence

Code is AGPL-3.0-only. `docs/`, this README and `AGENTS.md` are CC-BY-4.0. See `REUSE.toml`.
