## Files that only make sense together

When one file uses names that another file of the plan makes, the two belong together: a store and the code that calls it, or a page with its script and its style. As single tasks they would be written one after another, each waiting for the last. Make them a **group** instead: its files are written at the same time by different workers, then tested and reviewed together. Most programs with more than two files have at least one group. A file that uses nothing from the others, and that they do not use, stays a single task.

The same goes for files that have to change together: when the tests of the project pass again only after two files have changed, these two are a group.

For the files of a group, these rules go before rules 1 to 4:

- Every task of a group has the same `cluster`, a short name in small letters such as `loans`.
- One task of the group has `"setup":true`. It writes the tests of the whole group and, in every file of the group, the agreed names. A new function gets an empty body. A function that is already there keeps its body, also when its parameters change: emptying it would break tests that pass today, and AF refuses that. The task that owns the file replaces the body. The setup task's `files_touched` lists all files of the group and their tests. Its `prompt` gives every name that one file uses from another: each type with its fields, each function with its parameters and results, each address with the JSON it takes and gives, each page element with its id. Whatever is not named there, the workers have to guess.
- Every other task of the group writes one file and no test. Its `prompt` says what the bodies in that file do. It needs no `depends_on` for the other tasks of the group.
- In `tests`, `task` is the task whose file makes the test pass, and `file` is a test file that the setup task lists.
- In a new Go program, the setup task of the first group also writes `go.mod` and `main.go` with a small `main` function.
- A group has at most {{MOST}} files to write, tests not counted. Two small groups are better than a large one.
- When a task outside the group, or another group, needs something from it, it depends on one of the group's tasks.

`{"id":"T1","title":"Set up loans","cluster":"loans","setup":true,"files_touched":["loans.go","due.go","loans_test.go"],"prompt":"..."}`
`{"id":"T2","title":"Loans","cluster":"loans","files_touched":["loans.go"],"prompt":"..."}`
