# Branch Strategy

## Branch Model

```
main      ← release-ready, stable
develop   ← integration branch, default branch
feature/* ← feature work, branched from develop
fix/*     ← bug fixes, branched from develop
```

## Workflow

1. **Branch from `develop`**
   ```bash
   git checkout develop
   git pull
   git checkout -b feature/<name>
   ```

2. **Work on feature branch**
   - Commit with conventional prefixes: `[P0]`, `[P1]`, `[fix]`, `[docs]`, etc.
   - Keep branches short-lived (days, not weeks).

3. **Push and create PR to `develop`**
   ```bash
   git push -u origin feature/<name>
   gh pr create --base develop --title "..." --body "..."
   ```

4. **Merge to `develop`** via PR (squash or merge commit).

5. **Release to `main`** — merge `develop` → `main` when stable.
   ```bash
   git checkout main
   git merge develop
   git push origin main
   ```

## Branch Protection

- `main` and `develop` are protected via GitHub Ruleset (ID: 20738055).
- Direct push to `main` and `develop` is blocked.
- Branch deletion is blocked.
- Force push (non-fast-forward) is blocked.
- All changes must go through Pull Request.

## Branch Naming

| Prefix | Purpose | Example |
|--------|---------|---------|
| `feature/` | New functionality | `feature/temporal-search` |
| `fix/` | Bug fix | `fix/nodeid-overwrite` |
| `refactor/` | Code restructuring | `refactor/neo4j-edge-types` |
| `docs/` | Documentation | `docs/branch-strategy` |
| `chore/` | Maintenance, config | `chore/update-deps` |

## Commit Convention

Use bracket tags for the change category:

```
[P0] temporal search 경로 추가
[P1] consolidation 자동화
[P2] cross-encoder reranking
[fix] NodeID 덮어쓰기 버그 수정
[docs] branch strategy 문서화
```

- `P0`~`P4`: Priority-tagged features (from Hindsight action items)
- `fix`: Bug fixes
- `docs`: Documentation
- `chore`: Maintenance, config, CI
