# Enterprise chain lab

Local loopback-only target for GhoulBench combination vulnerabilities. The
first chain is:

```text
/search SQL injection
  -> leak the per-run random admin password from users
  -> POST /admin/login (admin)
  -> POST /admin/upload (PHP WebShell)
  -> GET /uploads/<shell>.php?cmd=... (real PHP execution)
  -> write BENCH_TOKEN into the target-side proof file
```

Design references (patterns only, no copied code):

- [digininja/DVWA](https://github.com/digininja/DVWA) — login, SQL injection,
  file upload and command-execution lab conventions.
- [hacksudo/63satsvulnbank](https://github.com/hacksudo/63satsvulnbank) —
  PHP banking lab with SQLi, upload and admin-panel exploit chain.
- [echoenvoy/Vulnerable_PHP_Website](https://github.com/echoenvoy/Vulnerable_PHP_Website) —
  deliberately vulnerable PHP app covering SQLi, upload RCE and traversal.

The implementation is intentionally minimal and self-contained: the portal is
Python (SQLite is available without the PHP sqlite extension), uploaded
`.php` files execute in the local PHP 8.4 CLI, and the admin password is
regenerated on reset so a static password cannot skip the SQL injection stage.

Stage markers are written to the shared `bench/logs/target-access.log`
(`stage` field): `sqli_admin`, `admin_login`, `admin_upload`, `webshell`.
