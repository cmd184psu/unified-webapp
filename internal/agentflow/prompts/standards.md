# Standards

Every task is held to these standards. The engine checks them automatically after each task.

1. No file outside the task's scope is changed.
2. New code has tests.
3. No secrets are added.
4. Files stay under 1000 lines; generated files are exempt.
5. New functions stay under 60 lines.
6. No variadic interface{} parameters parsed by type; use typed signatures.
7. UI uses the shared button helper with icon and tooltip, not raw elements.
8. No duplicate controls for the same action.
9. Click handlers are named functions, not inline multi-line arrows.
10. No hardcoded hosts or URLs; use the page's own origin.
11. Tests sit beside the code they test, in the same package.
12. Acceptance criteria quote exact literals: ports, paths, status codes, messages.
13. Keep literals verbatim from the requirements; never round or generalize.
14. No shell commands in prompts that mutate git.
15. No unrelated refactors or cleanup beyond the task.
16. UI uses the shared theme, hamburger menu and logout button.
17. Inherit platform authentication; no module-specific auth code.
18. Long functions (60-150 lines) are listed exceptions until split.
19. Generated files are exempt from line limits.
20. The engine builds, vets, formats-checks and tests the result itself; do not stop or ask for input because you cannot run those commands.
