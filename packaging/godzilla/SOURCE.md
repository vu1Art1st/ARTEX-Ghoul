# GSL5 `gsl5.jar` (third-party artifact)

This directory vendors a prebuilt `gsl5.jar` from the GSL5 project for Ghoul's
Godzilla official protocol bridge (`B6`). It is used as an external Java
library: Ghoul's own `GodzillaBridge.java` helper compiles against it at
runtime; no GSL5 source code is copied into this repository.

- Project: GSL5 — Godzilla Super Loader 5
- Upstream repository: https://github.com/kali789123/GodzillaSuper
- Release tag: `3.1.9.2` (published 2026-12-16)
- Asset URL: https://github.com/kali789123/GodzillaSuper/releases/download/3.1.9.2/gsl5.jar
- Downloaded: 2026-12-24 (by Ghoul maintainers, per user decision to use official 3.1.9.2)
- File: `gsl5.jar`
- Size: 80,296,769 bytes
- SHA256: `b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31`
- Embedded `RELEASE_TAG` observed in `core/ApplicationContext.class`: `3.1.9.1`
  (the 3.1.9.2 release asset still reports 3.1.9.1 in the class constant; this is
  recorded for traceability, not modified by Ghoul).

## Licensing / redistribution

The GSL5 repository's README contains a disclaimer (authorized security testing
only) but no project-level open-source license file. The `gsl5.jar` bundles
third-party libraries under their own licenses; the embedded Apache-2.0 text is
preserved under `licenses/LICENSE.txt`, and the PostgreSQL license text under
`licenses/LICENSE-META`. The owner of this repository decided to use the
official 3.1.9.2 release asset directly; redistribution outside this authorized
deployment requires checking with the upstream author.

## Security notes

- The JAR includes `core/ApplicationConfig` license validation code and GUI/MCP
  surfaces. Ghoul only invokes the protocol/crypto/generation classes through its
own helper; if a headless run hits a license gate, replace the JAR with one the
owner authorizes and verify `webshell_godzilla operation=list`.
- Do not unpack and redistribute individual classes from this JAR.
- `GHOUL_GODZILLA_JAR` can override the JAR path without changing code.
