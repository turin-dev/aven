## What and why

<!-- The problem and the user-visible change. -->

## How

<!-- Implementation notes, and anything reviewers should look at closely. -->

## Checklist

- [ ] The base is `preview` (`main` only for a hotfix), the branch is `dev/YYYY-MM-feature-name` and the title is a Conventional Commits subject (`feat(scope): ...`), see CONTRIBUTING.md
- [ ] `gofmt`, `go vet ./...` and `go test ./...` pass; for UI changes, `cd web && npm run typecheck && npm run i18n:check && npm test`
- [ ] Tests for behavior changes; docs updated
- [ ] Breaking API, database migration, deployment or configuration changes are called out
- [ ] User-visible changes have a line under Unreleased in `CHANGELOG.md`
- [ ] No real credentials, private hostnames or user data
