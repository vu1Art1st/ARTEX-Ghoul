# 合并参考树来源清单（2026-12-25）

> 生成于四棵参考树删除前：按已跟踪文件中的 `Ported/Adapted from <repo>@<commit>` 头注释汇总，供此后溯源；共享文件只追加函数/类型的细节以各吸收台账为准。`Sophon` 为按 `docs/plans/sophon-absorption.md` V3 的原生实现，未复制源码，故无源码文件条目。

## BaaRai/ARTEX

- 参考目录（已删除）：`.reference/BaaRai-ARTEX`
- 上游 commit：`95c5cea79bcfecdaf46328d8a84e78f73ba9bf49`
- 吸收台账：`docs/plans/baarai-artex-absorption.md`
- 含来源头的已跟踪文件（66 个）：

  - `agent/antipoll.go`
  - `agent/antipoll_test.go`
  - `agent/budget.go`
  - `agent/coverage.go`
  - `agent/coverage_frontier.go`
  - `agent/coverage_input.go`
  - `agent/coverage_ledger.go`
  - `agent/data_envelope.go`
  - `agent/discovery_gate.go`
  - `agent/noise_profile.go`
  - `agent/noise_profile_test.go`
  - `agent/untrusted_boundary_test.go`
  - `agent/untrusted_prompt.go`
  - `cmd/ghoul-evidence-verify/main.go`
  - `cmd/ghoul-evidence-verify/main_test.go`
  - `db/android_frontier.go`
  - `db/android_scope_helpers.go`
  - `db/cors_verification.go`
  - `db/coverage_frontier.go`
  - `db/coverage_ledger.go`
  - `db/coverage_risk_alias.go`
  - `db/finding_traffic.go`
  - `db/finding_verification_state.go`
  - `db/proxy_pool.go`
  - `db/proxy_pool_b3_test.go`
  - `docs/plans/baarai-artex-absorption.md`
  - `egress/checkpoint.go`
  - `egress/checkpoint_test.go`
  - `egress/current_test.go`
  - `egress/egress.go`
  - `egress/egress_test.go`
  - `egress/hostkey_test.go`
  - `egress/pace.go`
  - `egress/pace_test.go`
  - `evidence/exportverify/verify.go`
  - `evidence/exportverify/verify_test.go`
  - `intercept/target_scope.go`
  - `report/quality.go`
  - `server/coverage_frontier.go`
  - `server/engine_budget.go`
  - `server/finding_evidence_verify_b1_test.go`
  - `server/finding_verification.go`
  - `server/noise.go`
  - `server/proxy_check.go`
  - `server/proxy_check_api_b3_test.go`
  - `server/proxy_check_b3_test.go`
  - `server/proxy_pool.go`
  - `server/proxy_pool_b3_test.go`
  - `server/traffic_har.go`
  - `server/traffic_har_b2_test.go`
  - `server/traffic_ingest.go`
  - `server/traffic_retention.go`
  - `server/traffic_retention_b2_test.go`
  - `traffic/external.go`
  - `traffic/har.go`
  - `traffic/har_test.go`
  - `traffic/retention_test.go`
  - `traffic/rewrite/compile.go`
  - `traffic/rewrite/engine.go`
  - `traffic/rewrite/matchers_export.go`
  - `traffic/rewrite/rule.go`
  - `traffic/rewrite/trace.go`
  - `traffic/rewrite_hooks.go`
  - `traffic/rewrite_hooks_test.go`
  - `traffic/rewrite_support.go`
  - `traffic/traffic.go`

## chu0119/Pojun

- 参考目录（已删除）：`.reference/chu0119-Pojun`
- 上游 commit：`53d480c98680e51fda45ec4bbe1b101fdeca43d9`
- 吸收台账：`docs/plans/chu0119-pojun-absorption.md`
- 含来源头的已跟踪文件（35 个）：

  - `agent/coverage_matrix.go`
  - `agent/dimension.go`
  - `agent/pojun_b3_test.go`
  - `agent/pojun_b5_vision_test.go`
  - `agent/pojun_coverage_matrix_test.go`
  - `agent/tools_artifacts.go`
  - `agent/tools_image.go`
  - `agent/vision.go`
  - `cmd/ghoul-maint/main.go`
  - `db/coverage_matrix_data.go`
  - `db/pojun_b3_test.go`
  - `db/task_artifacts.go`
  - `docpreview/preview.go`
  - `docpreview/preview_test.go`
  - `docs/plans/chu0119-pojun-absorption.md`
  - `report/docx.go`
  - `report/docx_build.go`
  - `report/goals.go`
  - `report/report.go`
  - `report/sanitize.go`
  - `server/artifact_autobind.go`
  - `server/artifact_data_preview.go`
  - `server/artifact_preview.go`
  - `server/artifacts.go`
  - `server/http_names.go`
  - `server/pojun_b3_artifacts_path_test.go`
  - `server/pojun_b3_artifacts_quota_test.go`
  - `server/pojun_b3_artifacts_test.go`
  - `server/report_docx.go`
  - `server/report_docx_batch.go`
  - `web/src/app/(main)/function/tasks/detail/page.tsx`
  - `web/src/components/artifact-data-viewer.tsx`
  - `web/src/components/artifact-gallery.tsx`
  - `web/src/components/zoomable-image-dialog.tsx`
  - `web/src/lib/api.ts`

## wpsec/ARTEX-Pro

- 参考目录（已删除）：`.reference/wpsec-ARTEX-Pro`
- 上游 commit：`1bc088e1a0edab7db58d6eaafa63c58dda3dfef6`
- 吸收台账：`docs/plans/wpsec-artex-pro-absorption.md`
- 含来源头的已跟踪文件（20 个）：

  - `agent/delivery_report_template.go`
  - `agent/provider.go`
  - `db/finding_delivery_reports.go`
  - `docs/plans/wpsec-artex-pro-absorption.md`
  - `server/burp_package.go`
  - `server/burp_package_b1_test.go`
  - `server/delivery_report.go`
  - `server/delivery_report_migration.go`
  - `server/delivery_report_template.go`
  - `server/report_eval.go`
  - `server/report_eval_b3_test.go`
  - `server/scheduler.go`
  - `tools/report-eval/corpus.go`
  - `tools/report-eval/corpus_test.go`
  - `web/src/app/(main)/function/findings/detail/_components/delivery-report-section.tsx`
  - `web/src/app/(main)/function/tasks/detail/_tabs/report-tab.tsx`
  - `web/src/components/burp-package-download-button.tsx`
  - `web/src/lib/cvss-v4.ts`
  - `web/src/lib/delivery-report.test.ts`
  - `web/src/lib/delivery-report.ts`

## Sophon

- 参考目录（已删除）：`.reference/Sophon`
- 上游 commit：`c745f88e2660ac64a3251728cbd6cbc719785a6d`
- 吸收台账：`docs/plans/sophon-absorption.md`
- 实现方式：原生重写；未复制 Sophon 源码/文案/YAML/UI，因此无 Ported-from 文件清单。

## 共享文件说明
共享大文件（`agent/worker.go`、`agent/planner.go`、`agent/tools.go`、`db/tasks.go`、`db/schema.sql`、`server/server.go`、`web/src/lib/types.ts` 等）只做了函数级/字段级追加接线，未整文件替换；具体批次和偏差见上述吸收台账。
