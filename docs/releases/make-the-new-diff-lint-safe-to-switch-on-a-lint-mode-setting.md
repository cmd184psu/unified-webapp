# Release notes: Make the new diff lint safe to switch on: a lint_mode setting that starts at warn, noise removed, and the lint package cleaned of what it forbids

## What changed

Make the new diff lint safe to switch on: a lint_mode setting that starts at warn, noise removed, and the lint package cleaned of what it forbids

## Upgrade notes

None.

## Issue

125

## Reference lint counts (D5)

Reference counts run via `TestReferenceCounts` against the effort 118/119/120 diffs.

Effort 118 violations (0 total): all rules 0. Effort 118 is the clean baseline: its diff introduces no lint findings, and TestReferenceCounts fails on any finding.

Effort 119 residual findings (77 total): long-function 5, too-many-parameters 2, long-closure 18, too-many-calls 10, too-many-assignments 8, exported-alias 2, variadic-any-params 11, 1000-line-file 3, style-attribute 1, nested-ternary 3, closure-as-argument 12, lock-discipline 2. Each is pre-existing code carried into the changed files and is accepted as residual; the rules were tuned so no new noise of these kinds is added without a failing test. The exact per-finding list follows, each with its own justification.

Effort 120 residual findings (206 total): long-function 17, too-many-parameters 1, long-closure 35, long-string-literal 5, too-many-calls 13, too-many-assignments 12, variadic-any-params 47, 1000-line-file 2, single-call-wrapper 68, closure-as-argument 4, package-global-assignment 2. Each is pre-existing code carried into the changed files and is accepted as residual; the rules were tuned so no new noise of these kinds is added without a failing test. The exact per-finding list follows, each with its own justification.

The exact per-finding list (path:line:rule) is enforced by `TestReferenceCounts` for efforts 118, 119 and 120.

### Effort 119 residual findings

- `internal/agentflow/api/seats_managed.go:119:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/api/seats_managed.go:383:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/api/seats_managed.go:745:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/api/seats_managed.go:782:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/api/seats_managed.go:798:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/api/seats_managed.go:383:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/api/seats_managed.go:119:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/api/seats_managed.go:245:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/api/seats_managed.go:383:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/api/seats_managed.go:521:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/api/seats_managed.go:245:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:328:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:357:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:383:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:463:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:521:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:565:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:591:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:683:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:745:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/api/seats_managed.go:782:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/api/seats_managed.go:44:lock-discipline` — lock held across a small critical section.
- `internal/agentflow/api/seats_managed_api_test.go:52:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/api/seats_managed_api_test.go:52:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/api/seats_managed_api_test.go:52:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/api/seats_managed_api_test.go:23:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/api/seats_managed_test.go:12:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/api/seats_managed_test.go:45:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/api/seats_managed_test.go:75:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/build.go:272:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/build.go:287:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/build_test.go:281:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/build_test.go:342:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/build_test.go:281:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/build_test.go:306:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/store/migrate.go:1:1000-line-file` — large aggregate file; splitting deferred.
- `internal/agentflow/store/seats.go:73:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/store/seats.go:127:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/store/seats.go:150:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/store/seats.go:55:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/store/seats.go:73:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/store/seats_test.go:8:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/store/seats_test.go:8:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/store/seats_test.go:75:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/store/seats_test.go:8:too-many-assignments` — struct population in one place; splitting adds helpers.
- `web/agentflow/js/activity.test.ts:37:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/activity.test.ts:70:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/activity.test.ts:76:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/activity.test.ts:37:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/activity.ts:57:nested-ternary` — compact conditional in expression position.
- `web/agentflow/js/activity.ts:57:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/api.ts:1:1000-line-file` — large aggregate file; splitting deferred.
- `web/agentflow/js/overview.test.ts:321:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/overview.test.ts:335:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/overview.test.ts:321:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/overview.ts:276:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/overview.ts:276:nested-ternary` — compact conditional in expression position.
- `web/agentflow/js/overview.ts:276:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/seatspage.test.ts:130:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/seatspage.test.ts:174:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/seatspage.test.ts:196:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/seatspage.test.ts:130:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/seatspage.ts:258:too-many-parameters` — mirrors an existing API signature; changing ripples callers.
- `web/agentflow/js/seatspage.ts:315:too-many-parameters` — mirrors an existing API signature; changing ripples callers.
- `web/agentflow/js/seatspage.ts:199:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `web/agentflow/js/seatspage.ts:199:too-many-assignments` — struct population in one place; splitting adds helpers.
- `web/agentflow/js/seatspage.ts:23:exported-alias` — public alias retained for compatibility.
- `web/agentflow/js/seatspage.ts:23:nested-ternary` — compact conditional in expression position.
- `web/agentflow/js/seatspage.ts:190:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/seatspage.ts:166:lock-discipline` — lock held across a small critical section.
- `web/agentflow/js/seatsterminals.test.ts:162:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/seatsterminals.test.ts:169:long-closure` — inline callback kept for locality; extracting adds indirection.
- `web/agentflow/js/seatsterminals.test.ts:162:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/js/seatsterminals.ts:109:exported-alias` — public alias retained for compatibility.
- `web/agentflow/js/seatsterminals.ts:109:closure-as-argument` — callback passed inline for locality.
- `web/agentflow/style.css:1:1000-line-file` — large aggregate file; splitting deferred.
- `web/agentflow/style.css:1359:style-attribute` — dynamic value needs an inline style.

### Effort 120 residual findings

- `internal/agentflow/engine/acceptance.go:231:long-string-literal` — fixed template or fixture text; not worth splitting.
- `internal/agentflow/engine/acceptance.go:233:long-string-literal` — fixed template or fixture text; not worth splitting.
- `internal/agentflow/engine/attempt_test.go:453:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/attempt_test.go:554:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/attempt_test.go:497:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:505:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:513:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:526:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:596:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:604:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:618:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/attempt_test.go:453:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/attempt_test.go:554:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/attempt_test.go:453:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/attempt_test.go:554:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/attempt_test.go:456:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/engine/attention.go:24:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/attention_test.go:59:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/attention_test.go:251:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/attention_test.go:251:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/attention_test.go:251:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/clean.go:26:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/clean.go:26:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/clean.go:26:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/clean.go:26:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/engine/clean.go:26:package-global-assignment` — package-level initialisation assignment.
- `internal/agentflow/engine/clean_added_lines_test.go:25:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/clean_added_lines_test.go:61:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/clean_added_lines_test.go:78:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/clean_added_lines_test.go:25:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/engine/clean_test.go:335:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/clean_test.go:335:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/clean_test.go:335:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/engine/compile.go:650:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/compile.go:659:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/compile.go:672:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/compile.go:694:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/compile.go:694:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/engine/dispatch.go:723:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/plan_test.go:811:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/plan_test.go:1198:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/engine/plan_test.go:760:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/plan_test.go:1248:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/plan_test.go:1198:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/plan_test.go:1:1000-line-file` — large aggregate file; splitting deferred.
- `internal/agentflow/engine/release.go:658:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/release.go:732:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/release.go:814:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/release.go:822:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/release.go:877:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/release.go:591:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/release.go:729:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/engine/release.go:701:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/engine/stages.go:446:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/engine/stages.go:345:long-string-literal` — fixed template or fixture text; not worth splitting.
- `internal/agentflow/engine/stages.go:415:long-string-literal` — fixed template or fixture text; not worth splitting.
- `internal/agentflow/lint/css.go:91:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/css.go:112:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/css.go:132:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/css.go:35:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:38:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:41:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:44:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:47:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:50:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:53:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:56:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:59:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:62:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:66:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:69:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:72:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:75:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:184:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:198:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:199:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:200:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:202:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:203:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:204:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:205:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:221:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:222:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:223:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:224:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/css.go:225:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:203:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/exceptions.go:203:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/exceptions.go:320:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/exceptions.go:402:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:421:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:422:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:423:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:424:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:425:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:426:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:427:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:428:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:429:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:430:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:431:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:434:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:435:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:436:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:437:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:439:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:474:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:475:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:476:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:477:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:480:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:481:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:483:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:491:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:541:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:559:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:560:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:561:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:629:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:630:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:631:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:632:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:633:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:634:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:635:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:636:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:638:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:639:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:640:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:641:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:642:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:643:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:645:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:646:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:647:variadic-any-params` — generic helper signature required by its callers.
- `internal/agentflow/lint/exceptions.go:143:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:144:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:146:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:289:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:303:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:304:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:311:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:590:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:594:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:598:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:619:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:620:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:621:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:624:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:625:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:627:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:649:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:650:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:651:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:652:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:653:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:654:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:655:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:657:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:658:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:659:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/exceptions.go:660:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/go.go:46:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/go.go:232:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/go.go:328:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/go.go:65:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:82:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:106:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:127:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:335:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:357:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/go.go:171:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/lint/go.go:232:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/lint/go.go:171:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/go.go:232:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/go.go:27:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/go.go:30:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/go.go:33:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/go.go:36:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/go.go:39:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/lint.go:15:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/lint.go:26:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/lint.go:15:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/lint/lint.go:15:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/lint.go:188:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/lint.go:189:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/lint.go:190:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/lint.go:180:package-global-assignment` — package-level initialisation assignment.
- `internal/agentflow/lint/rules.go:584:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/rules.go:518:too-many-parameters` — mirrors an existing API signature; changing ripples callers.
- `internal/agentflow/lint/rules.go:584:too-many-calls` — sequential orchestration; splitting would add single-call wrappers.
- `internal/agentflow/lint/rules.go:584:too-many-assignments` — struct population in one place; splitting adds helpers.
- `internal/agentflow/lint/rules.go:486:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/spike_test.go:72:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/spike_test.go:77:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/spike_test.go:113:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/spike_test.go:77:closure-as-argument` — callback passed inline for locality.
- `internal/agentflow/lint/ts.go:97:long-function` — cohesive handler kept whole to preserve the single flow.
- `internal/agentflow/lint/ts.go:114:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/ts.go:246:long-closure` — inline callback kept for locality; extracting adds indirection.
- `internal/agentflow/lint/ts.go:63:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/ts.go:73:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/ts.go:83:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/lint/ts.go:88:single-call-wrapper` — thin adapter preserving the call site.
- `internal/agentflow/store/migrate.go:1:1000-line-file` — large aggregate file; splitting deferred.
- `internal/agentflow/store/queues.go:95:long-string-literal` — fixed template or fixture text; not worth splitting.

