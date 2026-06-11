# T1. Obsidian 소스 코드 제거

> 완료일: 2026-06-12
> 상태: ✅

## 목표

Obsidian을 입력 소스에서 완전 제거, 출력(시각화) 전용으로 명확화

## 완료 작업

- [x] `internal/reindex/obsidian.go` 삭제
- [x] `cmd/hyuncello-kg/reindex.go`에서 obsidian 분기 제거
- [x] `config/config.go`에서 `DefaultObsidianVaultPath` 상수 제거
- [x] `config.yaml`에서 `paths.vault` 제거 (obsidian 출력 경로는 유지)
- [x] Go 전체 `grep "obsidian"` 참조 정리
- [x] `README.md` 업데이트 (Obsidian=출력 전용 명시)

## 검증

`grep -rn "obsidian" --include="*.go"` → 소스로서의 참조 0건 ✅
