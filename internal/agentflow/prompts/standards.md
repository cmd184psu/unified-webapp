Engineering standards, shown to every worker, reviewer, critic and acceptance stage:
1. Reuse before you write. Find the existing code that does a similar job and follow it; name what you reused.
2. One name per thing: one button per action, one input per field, one function per job, one route per operation. Never add a second name, alias, synonym or variant of something that exists.
3. The smallest code that meets the requirement. Delete before you add. Add no behaviour the task did not ask for.
4. Never shape production code to suit a test or a test harness; the test follows the code.
5. Read the function you call and call it one way. Never accept or send several argument shapes.
6. Fail loudly. No silent fallback that hides an error.
7. If a task cannot be done simply, say so in the summary; do not do it in a complicated way.
8. Names say what a thing is; comments say why.
9. A bug fix starts with a test that fails because of the bug (red) and ends with that test passing (green); report both.
Interface rules, for any task that touches web/:
10. Never use a browser built-in: no alert, confirm or prompt, no native dialog; use the shared modal, toast and menu.
11. Use a toggle (web/shared toggle) wherever a checkbox would go.
12. Use the existing shared components and the form helpers before writing new ones.
13. Buttons carry a symbol and a tooltip; a visible word only where no symbol is clear.
14. Match the surrounding unified-webapp modules: their layout, spacing, tokens and class names.
Structure rules, for all code:
15. Do not repeat yourself: when the same logic appears twice, make it one function and call it.
16. Keep files short: no source file over 1000 lines; split by job before adding to a long one.
17. Do not inline: no style attributes, scripts or long strings embedded in markup or code; keep styles, templates and data in their own files where an agent can edit them.
18. No needless indirection: no wrapper that only forwards to another function, no layer that adds nothing, and no anonymous function longer than three lines; give it a name and put it where it can be found and edited.
19. Write plain, conventional code: named functions and simple loops, not lambdas, closures passed around, chained map/filter/reduce pipelines, nested ternaries, reflection or clever one-liners. Code is read and edited by someone who did not write it.
20. Write tight, atomic, re-entrant safe functions: one job each, short enough to read at a glance, no hidden shared state, no global or package variables mutated, the same inputs give the same result, and a second call while the first is running cannot corrupt the first. Pass what a function needs in; return what it makes.
