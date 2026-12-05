<!-- erga:protocol begin version=1 -->
## erga work protocol

this project records task state with erga, and a successor must be able to continue the task from the task files alone. first select the repository with the same rules erga uses, from the current directory. when `ERGA_DIR` is set to a non-empty path, that path is the erga directory and parent directories are not searched. a relative path is resolved from the current directory. when `ERGA_DIR` is unset, the erga directory is the nearest `.erga` directory found by starting at the current directory and moving up. when `ERGA_DIR` is empty, or no erga directory is selected, stop: do not edit task files and do not record a checkpoint. the task files are `work/handoff.md`, `work/task.md`, `work/plan.md`, and `work/decisions.md` inside the selected erga directory. run each erga command from the current directory, without `-C` and without changing `ERGA_DIR`, so the command selects that same repository. follow these steps.

1. before starting, read `work/handoff.md`, `work/task.md`, and `work/plan.md` in the selected erga directory. a missing file is not an error.
2. keep `work/plan.md` in the selected erga directory current: mark a step `- [x]` when it is done, and add or change steps when the plan changes.
3. when you choose between alternatives, append the decision to `work/decisions.md` in the selected erga directory, with the reason and the rejected options.
4. after completing a meaningful step, record a checkpoint: run `erga add -A`, then `erga commit --kind checkpoint -m "<summary>"`. the work tree contains only task state, so staging everything is safe.
5. never copy session transcripts, raw tool output, credentials, or other secrets into the task files. `erga add -A` stages every task file, and transcript contents must never be committed. write what a successor needs in your own words.
6. before stopping, rewrite `work/handoff.md` in the selected erga directory for a reader with no access to this session: the current state, what is done, what remains, and open questions. then record a checkpoint as in step 4.

<!-- erga:protocol end -->
