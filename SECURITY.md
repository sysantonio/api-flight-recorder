# Security and trust boundaries

Use synthetic HTTP requests and reviewed handlers for regression fixtures. Fixtures, headers, request bodies and response bodies may contain credentials, personal information or customer data. Sanitize them before committing or sharing. Do not execute untrusted handler code outside an isolated test environment.

## Reporting a suspected vulnerability

Use GitHub private vulnerability reporting if available; otherwise request a private reporting channel without posting exploit material, secrets or customer data publicly. Provide a minimal reproducible example using synthetic data, the affected version or commit, and the expected and observed behavior.

Automated tests are not an independent security certification. This policy does not grant additional rights under the repository's LICENSE.
