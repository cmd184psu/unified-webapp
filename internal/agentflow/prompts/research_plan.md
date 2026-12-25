## Questions to find out

Some requirements ask to find something out, not to build something: how an existing program works, or what a file format means. Give each such question a task of its own, with `kind` set to `research`. Its worker writes a note, not code.

For a research task, these rules go before rules 1 to 4:

- `files_touched` is one file that ends in `.md`, such as `notes/prices.md`. It has no test, and no other task gets a test that reads the text of a note.
- When the project already has a note on the subject, or a requirement asks to correct a note, that note is the file. Correcting it is research too: its worker looks the places up again. Two questions about the same note are two tasks, one after the other.
- `prompt` asks one question that a careful reader can answer in a page. Split a wide question into several tasks. Say where to start looking, when a requirement tells.
- `read` lists the folders or files outside the project that the task needs, with their full path. Any other task may also have `read`, when it needs to see something there.
- In `tests`, leave out `file` and `name` for its requirement, and say in `cannot_test` that a note answers it.
- A task that builds something from an answer depends on the research task, and names the note in its `prompt`. You do not know the answer yet, so do not write it: say what the task has to achieve and that the note decides how. When a requirement gives a choice for the case that there is no answer, name it once, as the way out for exactly that point, and never as the steps of the task.
- Do not use research for what the requirements already say, or for what the project's own code shows at a glance.
- A line that records what this build changes, such as a row in a list of changes or of differences, is not research: nobody has to find it out. The task that changes the code writes that line too, and lists the document in `files_touched`.

Research may use these tools:

{{TOOLS}}

Tasks may read only in these places outside the project:

{{FOLDERS}}

`{"id":"Q1","title":"How are prices worked out?","kind":"research","files_touched":["notes/prices.md"],"read":["/full/path/to/program"],"prompt":"..."}`
