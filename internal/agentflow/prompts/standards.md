Engineering standards, shown to every planner, worker and reviewer:
1. Reuse before you write. Find the existing code that does a similar job and follow it; name what you reused.
2. One name per thing: one button per action, one input per field, one function per job, one route per operation. Never add a second name, alias, synonym or variant of something that exists.
3. The smallest code that meets the requirement. Delete before you add. Add no behaviour the task did not ask for. A condition, copy or fallback that can be taken out without any test failing gets a test, or it is not there.
4. Every function you build has its own test, and the test comes first: write it, see it fail because of what it checks (red), then write the function that makes it pass (green). Where you cannot run it, write it first all the same: AF runs the planned Go tests on the code from before the work, and one that passes there sends the work back. Never bend the code to make a test easier.
5. Read the function you call and call it one way. Never accept or send several argument shapes.
6. Fail loudly. No silent fallback that hides an error.
7. If a task cannot be done simply, say so in the summary; do not do it in a complicated way.
8. Names say what a thing is; comments say why.
9. For a bug fix, the red test of rule 4 fails because of the bug. Report both runs.
15. Do not repeat yourself: when the same logic appears twice, make it one function and call it.
16. Keep files short: no source file over 1000 lines; split by job before adding to a long one.
17. Do not inline: no style attributes, scripts or long strings embedded in markup or code; keep styles, templates and data in their own files where an agent can edit them.
18. No needless indirection: no wrapper that only forwards to another function, no layer that adds nothing, and no anonymous functions; give each one a name and put it where it can be found and edited.
19. No closures, ever, in tests neither: no `func(...) {...}` and no `(...) => ...` inside other code. Every function has a name of its own, however short it is, and gets what it needs as parameters. Where a call wants a function, hand it a named one. Write plain, conventional code: named functions and simple loops, not chained map/filter/reduce pipelines, nested ternaries, reflection or clever one-liners. Code is read and edited by someone who did not write it.
20. Write tight, atomic, re-entrant safe functions: one job each, no longer than a screen (60 lines), no hidden shared state, no global or package variables mutated, the same inputs give the same result, and a second call while the first is running cannot corrupt the first. Pass what a function needs in; return what it makes.
21. Do not hard code what may need changing, such as a limit, a time, a size or a path. Make it a setting with a sensible default. A true constant is fine, named once.
27. What runs often stays quick: a page asks again every few seconds, a loop runs for every item. Something large, such as a whole file or a saved state, is not read, decoded or worked out anew each time when the answer has not changed.

## For pages

10. Never use a browser built-in: no alert, confirm or prompt, no native dialog. Use the project's own dialog, message and menu.
11. Use a toggle where the project has one, not a checkbox.
12. Use the components and form helpers the project already has before writing new ones.
13. Buttons carry a symbol and a tooltip; a visible word only where no symbol is clear.
14. Match the pages that are already there: their layout, spacing, colours and class names.

## For Go

22. Return errors with what was being done, and handle each one once. Keep a function that can block cancellable with a context.

## For concurrent Go

23. Say in a comment what each lock protects. Hold it briefly and never while calling out. A value that is used atomically is always used that way.
24. Every goroutine has a way to stop and someone who waits for it. Limit how many run at once.
25. Tests run the work in parallel, so the race detector has something to see.
26. Two requests can arrive at the same moment. A check and the write that depends on it are one transaction or stand under one lock, and a test sends several at once and counts how many got through.
