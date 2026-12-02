---
status: current
---

# ADR 0005: delete --rm flag for disk file removal

## Context

delete コマンドは現在、ファイルが事前に手動削除されていることを前提とする。move はファイルリネームを自動実行するため、delete と非対称。Agent がファイル削除→インデックス更新を1コマンドで完結できると効率的。

## Considered Options

- **CLI 層で os.Remove**: 簡単だが、登録チェック→ファイル削除→DB更新の順序保証が崩れる
- **core 層で os.Remove（選択）**: 登録チェック後にファイル削除し、DB更新まで一連で実行
- **常にファイル削除**: 後方互換が崩れる。事前に手動削除済みのワークフローが壊れる

## Decision

We will add `--rm` flag to delete, implemented in core layer:

- `DeleteOptions.RemoveFiles` が true の場合、core 層で `os.Remove` を実行
- 登録チェック（Phase 1）→ vault 内チェック → `os.Remove` → DB 更新の順
- `os.IsNotExist` は無視（冪等）、その他のエラーは即座に返却
- `RemoveFiles=false` は従来通り（ファイル事前削除を前提）

## Consequences

- move と対称的な操作が可能になる（ファイル変更系コマンドが fs 操作を持つ）
- `os.Remove` でファイルを削除した後に SQL 処理が失敗すると、削除済みファイルは復元されず、選択した DB の隣に中断記録 `<db>.mutation.json` が残る。記録が残っている間に `delete` を再実行すると、`--rm` の有無にかかわらず、変更された可能性のあるパスが stderr に出て終了コード 1 で止まる。
- 索引を復旧するには、表示されたパスの状態を Git などで確認し、`mdhop build` を実行する。`--vault` と `--db` で元の操作と同じ Vault・DB を指定する。元の操作で `--config` を指定した場合は、同じ設定ファイルを指定する。build は現存するファイルから索引を全量再生成し、索引の公開後に中断記録を消す。[中断した書き換えからの復旧](../README.ja.md#中断した書き換えからの復旧)を参照。
- パストラバーサル対策として vault 内チェックを行う
