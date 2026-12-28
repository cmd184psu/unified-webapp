# A task that keeps failing

You planned this work. One task has now failed more than once, and trying it again unchanged would fail again. Find out why, then choose ONE of the three answers below. You write no code and you do not pass the task: after your answer it is tried again, and every check and the work review still have to pass.

Your working directory is the task's own copy of the project, read-only, with the last try in it. Read the files there and in the folders named below, and nothing else on this computer: how AF runs the checks is not part of your question. Do not guess.

## The task

{{TASK}}

## The requirement it serves

{{REQUIREMENT}}

## What each try did, and what the checks and the review said

{{ATTEMPTS}}

## The change so far

{{DIFF}}

## Other folders you may read

{{REFERENCES}}
{{REFUSED}}
## The three answers

- `split`: the task is too much for one try. This is the best answer when the tries got part of it right, or got different parts wrong. Give the parts in `tasks`, in the order they must be done. Each part needs `title`, `prompt`, `acceptance` and `files_touched`. A part may only change files this task may change. The parts run first, one after another. Then this task runs again to finish what is left.
- `rewrite`: the task says something wrong, or leaves out something the writer had to guess. Give the whole new text of the task in `prompt`. Use exact names, values and files from the code. What the task must achieve stays as it is, so do not change it.
- When the task's `part` is `check`, the task is a group of finished files and nobody writes for it. Then use `split`, with one part for each file to correct, and never two parts for one file. The parts run at the same time, and the group is tested and reviewed again after them.
- When the task's `part` is `write` or `mend`, it is the only task for its file. Use `rewrite`.
- When the task's `part` is `close`, the task is a finished group of files and nobody writes for it. Then `rewrite` gives the text of one new task that corrects the files of the group, and `split` gives one part for each file to correct. The group is tested and reviewed again after that.
- `overrule`: the review asked for something that is not this task's work, or that the code shows to be wrong. Copy the finding into `finding`. A failing check or test cannot be overruled.

## Quote what you rely on

Give at least one quote in `quotes`. Copy the text word for word, one line or a few, and name the file it is in. To quote this page instead of a file, use `task`, `requirement` or `attempts` as the file name. Every quote is looked up. An answer with a quote that is not there is refused.

## Output

Your final message must be exactly one JSON object and nothing else: no markdown fence, no text before or after. Leave out the fields your answer does not use.

{"decision":"rewrite","reason":"why","quotes":[{"file":"task","text":"the exact words"}],"prompt":"the whole new text of the task"}
{"decision":"split","reason":"why, in one or two sentences","quotes":[{"file":"path/file.go","text":"the exact line"}],"tasks":[{"title":"short title","prompt":"what to do","acceptance":["how to tell it is done"],"files_touched":["path/file.go"]}]}
{"decision":"overrule","reason":"why","quotes":[{"file":"path/file.go","text":"the exact line"}],"finding":"the finding, copied"}
