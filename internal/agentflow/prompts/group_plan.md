## Groups: files that are tested together

Files that only make sense together are a **group**: a store and the code that calls it, or a page with its script and its style. AF tests and reviews them together. A file that uses nothing from the others, and that they do not use, stays without a group and is tested alone.

- Every task of a group has the same `cluster`, a short name in small letters such as `loans`.
- A group has at most {{MOST}} files to write, tests not counted. Two small groups are better than a large one.
- A file may use names of a file in another group. Name that task in `uses`, as within a group.
- In `tests`, `task` is the task whose file makes the test pass, and `file` is that task's own test file.

`{"id":"T1","title":"Loans","cluster":"loans","files_touched":["loans.go","loans_test.go"],"uses":["T2"],"prompt":"..."}`
`{"id":"T2","title":"Due dates","cluster":"loans","files_touched":["due.go","due_test.go"],"prompt":"..."}`

