# Standards

Every task is held to these standards. The engine checks them automatically after each task.

1. Reuse before you write: adapt existing code instead of rewriting it.
2. Prefer existing helpers and the standard library over new code.
3. Keep functions short and single-purpose.
4. Name things for what they do; avoid unexplained abbreviations.
5. Handle errors explicitly; never silently ignore them.
6. Avoid global mutable state; pass dependencies in.
7. Make operations idempotent where possible.
8. Use typed signatures; do not parse variadic interface{} by type.
9. Keep interfaces small and defined by their consumers.
10. Tests sit beside the code they test, in the same package.
11. Acceptance criteria quote exact literals: ports, paths, status codes, messages.
12. Keep literals verbatim from the requirements; never round or generalize.
13. No hardcoded hosts or URLs; use the page's own origin.
14. UI uses the shared button helper with icon and tooltip, not raw elements.
15. No duplicate controls for the same action.
16. Click handlers are named functions, not inline multi-line arrows.
17. UI uses the shared theme, hamburger menu and logout button.
18. Inherit platform authentication; no module-specific auth code.
19. Long functions are listed exceptions until split.
20. Write tight, atomic, re-entrant safe functions.
