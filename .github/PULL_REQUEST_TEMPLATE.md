## Summary

<!-- What does this PR change and why? -->

## Changes

- 

## Verification performed

<!-- Check only what you actually ran. NEVER run backend integration tests on a non-disposable DB (they TRUNCATE tables). -->

- [ ] Backend: `gofmt` clean and `go vet ./...` passes
- [ ] Backend: `go test -race` with `MUSICBOX_TEST_DATABASE_URL` pointing to a **dedicated disposable test DB** (not run if pure docs change)
- [ ] OpenAPI: updated `docs/api/openapi.yaml` if routes/params changed and ran `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security` **sequentially** (not concurrently with `go test`)
- [ ] Web: `npm run typecheck` and `npm run test` (and `npm run test:e2e` if playback/UI changed)
- [ ] Flutter: `flutter analyze` and `flutter test` (with platform device/emulator smoke for playback/background changes)
- [ ] Docker: `docker compose config` / stack smoke checked if compose, Dockerfile, Nginx or `scripts/` changed
- [ ] Documentation / `CHANGELOG.md` updated for user-visible changes

## Notes / risks

<!-- Anything reviewers should pay attention to (migrations, breaking API changes, platform-specific limits)? -->

**Security check:** this PR contains no `.env`, secrets, keystores, `key.properties` or real tokens.
