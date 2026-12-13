# RuoJi6/ARTEX 移植出处清单

> 来源：`https://github.com/RuoJi6/ARTEX` @ `c556195791832f207986059bbac46abf7737696e`（AGPL-3.0，本仓继续以 AGPL-3.0 分发）。
> 本清单在 `.reference/ARTEX` 归档删除时生成，作为溯源记录：新文件按头部注释逐条列出，共享文件另表列出（只做函数级合入，未整文件替换）。
> 恢复参考树：`git clone https://github.com/RuoJi6/ARTEX && cd ARTEX && git checkout c556195791832f207986059bbac46abf7737696e`。

## 新增文件（126）

| 目标文件 | 来源文件 | 类型 |
| --- | --- | --- |
| `Dockerfile.gateway` | — | 本仓新增 |
| `Dockerfile.sandbox` | — | 本仓新增 |
| `agent/sandbox_run.go` | `agent/{chat,mainagent,planner,worker}.go` | 整文件移植 |
| `agent/sandbox_tools.go` | `agent/sandbox_tools.go` | 整文件移植 |
| `agent/tmpdir.go` | `agent/worker.go` | 整文件移植 |
| `agent/tmpdir_test.go` | — | 本仓新增 |
| `agent/toolguard.go` | `agent/assembly.go` | 整文件移植 |
| `agent/webfetch.go` | `agent/webfetch.go` | 整文件移植 |
| `cmd/ghoul-gateway/iptables_linux.go` | `cmd/artex-gateway/iptables_linux.go` | 整文件移植 |
| `cmd/ghoul-gateway/iptables_other.go` | `cmd/artex-gateway/iptables_other.go` | 整文件移植 |
| `cmd/ghoul-gateway/main.go` | `cmd/artex-gateway/main.go` | 整文件移植 |
| `cmd/ghoul-gateway/main_test.go` | `cmd/artex-gateway/main_test.go` | 整文件移植 |
| `cmd/ghoul-gateway/tun_linux.go` | `cmd/artex-gateway/tun_linux.go` | 整文件移植 |
| `cmd/ghoul-gateway/tun_linux_test.go` | `cmd/artex-gateway/tun_linux_test.go` | 整文件移植 |
| `cmd/ghoul-gateway/tun_other.go` | `cmd/artex-gateway/tun_other.go` | 整文件移植 |
| `db/api_tokens.go` | `db/api_tokens.go` | 整文件移植 |
| `db/api_tokens_test.go` | `db/api_tokens.go` | 整文件移植 |
| `db/backup.go` | `db/backup.go` | 整文件移植 |
| `db/findings_bulk_delete_test.go` | — | 整文件移植 |
| `db/findings_edit_test.go` | — | 整文件移植 |
| `db/intercept_summary.go` | `db/intercept.go` | 整文件移植 |
| `db/intercept_summary_test.go` | — | 整文件移植 |
| `db/task_no_result.go` | `db/task_no_result.go` | 整文件移植 |
| `db/task_no_result_test.go` | `db/task_no_result_test.go` | 整文件移植 |
| `docker-compose.sandbox.yml` | `docker-compose.yml` | 本仓补充/改编 |
| `docs/plans/ruoji6-artex-absorption.md` | — | 本仓新增 |
| `docs/plans/ruoji6-artex-acceptance.md` | — | 本仓新增 |
| `docs/plans/ruoji6-artex-provenance.md` | — | 本仓新增 |
| `intercept/python_modules.go` | `intercept/python_modules.go` | 整文件移植 |
| `intercept/python_shell_environment.go` | `intercept/python_shell_environment.go` | 整文件移植 |
| `intercept/python_shell_environment_test.go` | `intercept/python_shell_environment_test.go` | 整文件移植 |
| `intercept/rule_match_test.go` | `intercept/rule_match_test.go` | 整文件移植 |
| `intercept/script_capture_test.go` | `intercept/review_context_test.go` | 整文件移植 |
| `intercept/script_resolution_test.go` | `intercept/script_resolution_test.go` | 整文件移植 |
| `intercept/scripts.go` | `intercept/scripts.go` | 整文件移植 |
| `intercept/scripts_test.go` | `intercept/scripts_test.go` | 整文件移植 |
| `intercept/shell_constants.go` | `intercept/shell_constants.go` | 整文件移植 |
| `intercept/shell_static.go` | `intercept/shell_static.go` | 整文件移植 |
| `intercept/static_sed.go` | `intercept/static_sed.go` | 整文件移植 |
| `intercept/static_sed_test.go` | `intercept/static_sed_test.go` | 整文件移植 |
| `internal/dockerproxy/proxy.go` | `internal/dockerproxy/proxy.go` | 整文件移植 |
| `internal/dockerproxy/proxy_test.go` | `internal/dockerproxy/proxy_test.go` | 整文件移植 |
| `internal/httpidentity/useragent.go` | `internal/httpidentity/useragent.go` | 整文件移植 |
| `internal/httpidentity/useragent_test.go` | — | 本仓新增 |
| `internal/sandbox/docker_client.go` | `internal/sandbox/docker_client.go` | 整文件移植 |
| `internal/sandbox/manager.go` | `internal/sandbox/manager.go` | 整文件移植 |
| `internal/sandbox/path.go` | `internal/sandbox/path.go` | 整文件移植 |
| `internal/sandbox/path_test.go` | — | 本仓新增 |
| `internal/sandbox/sandbox_test.go` | `internal/sandbox/sandbox_test.go` | 整文件移植 |
| `internal/sandbox/types.go` | `internal/sandbox/types.go` | 整文件移植 |
| `internal/toolguard/background.go` | — | 本仓新增 |
| `internal/toolguard/bash.go` | `internal/toolguard/bash.go` | 整文件移植 |
| `internal/toolguard/bash_test.go` | — | 本仓新增 |
| `internal/toolguard/capped_buffer.go` | — | 本仓新增 |
| `internal/toolguard/cgroup_linux.go` | — | 本仓新增 |
| `internal/toolguard/cgroup_linux_test.go` | — | 本仓新增 |
| `internal/toolguard/cgroup_other.go` | — | 本仓新增 |
| `internal/toolguard/config.go` | — | 本仓新增 |
| `internal/toolguard/config_test.go` | — | 本仓新增 |
| `internal/toolguard/env.go` | — | 本仓新增 |
| `internal/toolguard/env_test.go` | — | 本仓新增 |
| `internal/toolguard/proc_bsd.go` | — | 本仓新增 |
| `internal/toolguard/proc_linux.go` | — | 本仓新增 |
| `internal/toolguard/proc_other.go` | — | 本仓新增 |
| `internal/toolguard/proc_parse.go` | — | 本仓新增 |
| `internal/toolguard/proc_unix.go` | — | 本仓新增 |
| `internal/toolguard/proc_windows.go` | — | 本仓新增 |
| `internal/toolguard/runner.go` | — | 本仓新增 |
| `internal/toolguard/runner_test.go` | — | 本仓新增 |
| `internal/webfetch/webfetch.go` | `internal/webfetch/webfetch.go` | 整文件移植 |
| `internal/webfetch/webfetch_test.go` | — | 本仓新增 |
| `scripts/deploy-lib.sh` | `scripts/deploy-lib.sh` | 本仓补充/改编 |
| `scripts/ghoul-sandbox-firewall.sh` | `scripts/artex-sandbox-firewall.sh` | 整文件移植 |
| `server/basic_auth_internal_test.go` | — | 本仓新增 |
| `server/conversation_sandbox.go` | `server/conversation_sandbox.go` | 整文件移植 |
| `server/conversation_sandbox_test.go` | `server/conversation_sandbox_test.go` | 整文件移植 |
| `server/egress_blacklist.go` | `server/egress_blacklist.go` | 整文件移植 |
| `server/egress_blacklist_test.go` | `server/egress_blacklist_test.go` | 整文件移植 |
| `server/engine_workers.go` | `server/engine_workers.go` | 整文件移植 |
| `server/engine_workers_test.go` | `server/engine_workers_test.go` | 整文件移植 |
| `server/file_content.go` | `server/file_content.go` | 整文件移植 |
| `server/gateway_api.go` | `server/gateway_api.go` | 整文件移植 |
| `server/list_page.go` | `server/server.go` | 整文件移植 |
| `server/list_pagination_test.go` | `server/list_pagination_test.go，按本仓库` | 整文件移植 |
| `server/mcp_server.go` | `server/mcp_server.go` | 整文件移植 |
| `server/mcp_server_access.go` | `server/mcp_server_access.go` | 整文件移植 |
| `server/mcp_server_e2e_test.go` | `server/mcp_server_test.go` | 整文件移植 |
| `server/mcp_server_test.go` | `server/mcp_server_test.go` | 整文件移植 |
| `server/mcp_server_tools.go` | `server/mcp_server_tools.go` | 整文件移植 |
| `server/product_errors.go` | `server/product_errors.go` | 整文件移植 |
| `server/sandbox_api.go` | `server/sandbox_api.go` | 整文件移植 |
| `server/sandbox_attachments.go` | `server/sandbox_attachments.go` | 整文件移植 |
| `server/sandbox_attachments_test.go` | `server/sandbox_attachments_test.go` | 整文件移植 |
| `server/sandbox_internal_ssrf_test.go` | `server/sandbox_internal_ssrf_test.go` | 整文件移植 |
| `server/side_retention.go` | — | 本仓新增 |
| `server/system_backup.go` | `server/system_backup.go` | 整文件移植 |
| `server/system_backup_gate.go` | `server/system_backup.go）的恢复开关：本仓要求显式` | 本仓补充/改编 |
| `server/system_backup_gate_test.go` | — | 本仓新增 |
| `server/system_backup_test.go` | `server/system_backup_test.go` | 整文件移植 |
| `server/task_files.go` | `server/task_files.go` | 整文件移植 |
| `server/task_files_test.go` | `server/task_files_test.go` | 整文件移植 |
| `server/task_resume_test.go` | — | 整文件移植 |
| `server/task_runtime.go` | `server/task_runtime.go` | 整文件移植 |
| `server/task_runtime_test.go` | `server/engine_no_result_test.go` | 整文件移植 |
| `traffic/attribution.go` | `traffic/attribution.go` | 整文件移植 |
| `traffic/attribution_test.go` | `traffic/attribution_test.go` | 整文件移植 |
| `traffic/ca_bundle.go` | `traffic/ca_bundle.go` | 整文件移植 |
| `traffic/egress_blacklist.go` | `traffic/egress_blacklist.go` | 整文件移植 |
| `traffic/egress_blacklist_test.go` | `traffic/egress_blacklist_test.go` | 整文件移植 |
| `traffic/gateway_protocol.go` | `traffic/gateway_protocol.go` | 整文件移植 |
| `traffic/netflow_store.go` | `traffic/netflow_store.go` | 整文件移植 |
| `traffic/netstack.go` | `traffic/netstack.go` | 整文件移植 |
| `traffic/netstack_test.go` | `traffic/netstack_test.go` | 整文件移植 |
| `traffic/origdst_linux.go` | `traffic/origdst_linux.go` | 整文件移植 |
| `traffic/origdst_other.go` | `traffic/origdst_other.go` | 整文件移植 |
| `traffic/proxy_router.go` | `traffic/proxy_router.go` | 整文件移植 |
| `traffic/sniff.go` | `traffic/sniff.go` | 整文件移植 |
| `traffic/ssrf_guard.go` | `traffic/ssrf_guard.go` | 整文件移植 |
| `traffic/ssrf_guard_test.go` | `traffic/ssrf_guard_test.go` | 整文件移植 |
| `traffic/ssrf_proxy_test.go` | `traffic/ssrf_proxy_test.go` | 整文件移植 |
| `traffic/transparent.go` | `traffic/transparent.go` | 整文件移植 |
| `traffic/transparent_test.go` | `traffic/transparent_test.go` | 整文件移植 |
| `web/src/app/(main)/function/tasks/detail/_tabs/files-tab.tsx` | `web/src/app/(main)/function/tasks/detail/_tabs/files-tab.tsx` | 整文件移植 |
| `web/src/app/(main)/system/settings/_components/backup-card.tsx` | `server/system_backup.go` | 改编 |
| `web/src/app/(main)/system/settings/_components/mcp-server-card.tsx` | `web/src/app/(main)/system/settings/_components/mcp-server-card.tsx` | 改编 |
| `web/src/app/(main)/system/settings/_components/sandbox-card.tsx` | `web/src/app/(main)/system/settings/_components/sandbox-card.tsx` | 改编 |

## 共享文件（函数级合入，71）

这些文件**未被整文件替换**：只追加函数/类型/hook，或按本仓语义做小段接线改动（细节见台账各批「已知偏差」）。

| 文件 |
| --- |
| `CHANGELOG.md` |
| `README.md` |
| `agent/cancelcause.go` |
| `agent/capture.go` |
| `agent/chat.go` |
| `agent/mainagent.go` |
| `agent/planner.go` |
| `agent/promptcatalog.go` |
| `agent/runinfo.go` |
| `agent/side_questions_test.go` |
| `agent/tools.go` |
| `agent/worker.go` |
| `cmd/ghoul/main.go` |
| `db/asset_intercept.go` |
| `db/assets_test.go` |
| `db/conversation.go` |
| `db/findings.go` |
| `db/schema.sql` |
| `db/side_questions.go` |
| `db/side_questions_test.go` |
| `db/task_archives_restore.go` |
| `db/task_scope_test.go` |
| `db/tasks.go` |
| `db/tasks_test.go` |
| `go.mod` |
| `go.sum` |
| `install.sh` |
| `intercept/intercept.go` |
| `intercept/review_context.go` |
| `intercept/review_context_test.go` |
| `server/assembly_test.go` |
| `server/assets.go` |
| `server/basic_auth.go` |
| `server/conversations.go` |
| `server/customtool.go` |
| `server/dto.go` |
| `server/egress_probe.go` |
| `server/engine.go` |
| `server/engine_timeout.go` |
| `server/intercept.go` |
| `server/intercept_review_test.go` |
| `server/intranet_test.go` |
| `server/manager.go` |
| `server/orchestration.go` |
| `server/repeater.go` |
| `server/server.go` |
| `server/side_questions.go` |
| `server/side_questions_test.go` |
| `server/stage.go` |
| `server/sync_scopesentry.go` |
| `server/task_archive_package.go` |
| `server/task_archive_package_test.go` |
| `server/task_control.go` |
| `server/task_metadata.go` |
| `server/tools_wire_test.go` |
| `sidequestion/capture.go` |
| `traffic/traffic.go` |
| `update.sh` |
| `web/src/app/(main)/_components/sidebar/nav-main.tsx` |
| `web/src/app/(main)/function/findings/_components/findings-table.tsx` |
| `web/src/app/(main)/function/findings/page.tsx` |
| `web/src/app/(main)/function/tasks/detail/page.tsx` |
| `web/src/app/(main)/function/tasks/page.tsx` |
| `web/src/app/(main)/system/settings/page.tsx` |
| `web/src/components/approval-records.tsx` |
| `web/src/components/side-question-workspace.tsx` |
| `web/src/components/status-badge.tsx` |
| `web/src/hooks/use-side-questions.ts` |
| `web/src/lib/api.ts` |
| `web/src/lib/side-questions.ts` |
| `web/src/lib/types.ts` |
