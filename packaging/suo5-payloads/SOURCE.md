# suo5 server templates

This directory holds unmodified copies of the server-side templates published by the
upstream suo5 project. They are installed to `<dataDir>/tools/suo5-payloads/` and their
hashes are pinned in `packaging/tools-manifest.json`.

- Upstream repository: https://github.com/zema1/suo5
- Version: v2.2.0
- Commit: 6904c18e276c2dc36250838d68135a5893c4f66b
- License: MIT (see `LICENSE` in this directory; Copyright (c) 2021 koalr)

## File mapping and SHA-256

| Local file | Upstream path | SHA-256 |
| --- | --- | --- |
| `suo5.jsp` | `assets/java/suo5.jsp` | `dce872632388cd739190e1c7ffbb48beb89d8653e44ffa805852a2857699f13f` |
| `suo5.aspx` | `assets/dotnet/suo5.aspx` | `6e159e3e0ee8d5dc17a26b89c985761e35f0c52c0702027b88d8c5f8135d21af` |
| `suo5.php` | `assets/php/suo5.php` | `fd324c46f155c49f843429171b7aeabaf93f07474c0f58f937d8d3f2666fe883` |
| `suo5.js` | `assets/nodejs/suo5.js` | `1dea0a79f21ff7b74e5920cc8a6dc5aa6f3955b10afe3dc586776e3dff5b0364` |
| `LICENSE` | `LICENSE` | `5b7811ea5434fa0d6af9cd9e40d54f91d28bf52cb208a3c553695439722a736d` |

`suo5.js` ships with the package for completeness but is not mapped to a session kind by
the tunnel adapter yet.
