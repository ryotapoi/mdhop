---
status: current
---

# ADR 0012: Remove stale check for external rewrite targets in move

## Context

`mdhop move` rewrites links in external files (incoming and collateral rewrites) when a file is moved. Previously, all external rewrite target files were checked for stale mtime (DB mtime vs disk mtime) before proceeding.

Obsidian and iCloud sync frequently touch file mtimes without changing content. This caused `mdhop move` to fail with stale errors during consecutive moves, because external files rewritten by a previous move would have their mtime updated by Obsidian between operations.

## Considered Options

- **Keep stale check**: Safe but blocks consecutive moves in Obsidian environments. Users must run `build` between every move.
- **外部ファイルの mtime 検査を省く（選択）**。内容を伴わない mtime 更新で連続 move が止まることを避ける。書き換え候補を作る段階で、索引から計画した置換対象が現在の本文にあることを確かめる。

## Decision

`Move` と `MoveDir` は外部の書き換え対象（incoming と collateral）の mtime を DB と照合しない。移動するファイル自身の stale 検査は維持する。

## Consequences

- 外部ファイルの mtime だけが変わっても、書き換え対象が現在の本文と一致すれば、間に `build` を挟まず連続で move できる。
- 外部ファイルの編集による行ずれなどで、予定した行に対象リンクを必要な出現数だけ見つけられなければ、候補生成時にエラーを返す。ファイルの書き換え・移動、索引の更新、中断記録の作成はいずれもその検査の後に行う。[回帰テスト `TestMutationRejectsMissingRewrite`](../internal/core/mutation_rewrite_verification_test.go)を参照。
