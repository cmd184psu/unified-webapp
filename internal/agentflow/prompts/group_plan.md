## Files that only make sense together

Some files need each other: a store and the code that calls it, or a page with its script and its style. As single tasks they would wait for each other, one after another. Make them a **group** instead: its files are written at the same time by different workers, then tested and reviewed together. A file that can be built and tested without the others stays a single task.

- Every task of a group has the same `cluster`, a short name in small letters such as `loans`.
- One task of the group has `"setup":true`. It writes the tests of the whole group and, in every file of the group, the agreed names with empty bodies. Its `files_touched` lists all files of the group and their tests. Its `prompt` gives every name that one file uses from another: each type with its fields, each function with its parameters and results, each address with the JSON it takes and gives, each page element with its id. Whatever is not named there, the workers have to guess.
- Every other task of the group writes one file and no test. Its `prompt` says what the bodies in that file do. It needs no `depends_on` for the other tasks of the group.
- In `tests`, `task` is the task whose file makes the test pass, and `file` is a test file that the setup task lists.
- A group has at most {{MOST}} files to write, tests not counted. Two small groups are better than a large one.
- When a task outside the group, or another group, needs something from it, it depends on one of the group's tasks.

`{"id":"T1","title":"Set up loans","cluster":"loans","setup":true,"files_touched":["loans.go","due.go","loans_test.go"],"prompt":"..."}`
`{"id":"T2","title":"Loans","cluster":"loans","files_touched":["loans.go"],"prompt":"..."}`
