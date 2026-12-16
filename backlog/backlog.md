# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.33.1

- [ ] macOS の build が別綴りで指定された設定ファイルを索引で置き換えるのを防ぐ

  索引と設定ファイルに同じディレクトリエントリを指す Unicode の別綴りを指定し、同じ inode の別ハードリンクがあると、`F_GETPATH` がその別エントリ名を返す場合がある。build は設定と索引の衝突を見逃し、設定ファイルがあったパスを索引で置き換える。

  完了条件: macOS の `TestBuildRejectsAlternateConfigSpellings/combining-marks` の条件で、索引と設定のパスが同じエントリなら build を副作用前に拒否する。別のハードリンクを指定したときの挙動を維持し、OS が別エントリ名を返す場合も回帰テストで確かめる。変更範囲の見当は build の出力先衝突判定とテスト。

- [x] `scripts/verify.sh` で、`specs/` に未コミットの変更があるときだけ TLC を実行する

  TLC は今、`verify-formal-concurrent-index` と `verify-formal-mutation-interruption` の手動の skill からしか実行されず、`scripts/verify.sh` にも CI にも入っていない。モデルを書き換えても、skill を呼び忘れると検査されない。TLC はモデルだけを読むので、commit 済みの `specs/` はその commit の前の検査で確かめ済みとみなせる。Markhop は同じ考えで、`specs/` に未ステージ・ステージ済み・未追跡の変更があるときだけ実行する形にした（Markhop 5d5070e）。

  完了条件: `scripts/verify.sh` が、`specs/` に未ステージ・ステージ済み・未追跡の変更があるときだけ `specs/concurrent-index/check.sh` と `specs/mutation-interruption/check.sh` を実行する。変更がなければ、実行しなかったことを出力する。Git で判定できない場合は実行する。手動の skill と `docs/verification.md` の表の行はそのまま残し、自動で回る条件を `docs/verification.md` に書き足す。CI で Java や TLA+ tools がない場合の扱いも決めて書く。

- [ ] （本人確認）TLC が必要なときに検査環境の不足で CI を失敗させる運用を確認する

  モデルの検査が必要なときに未検査のまま CI が成功しないよう、Java や TLA+ tools がなければ失敗させる。クリーンなチェックアウトでは TLC 検査を省略する。

  一時チェックアウトを用意し、`CI=true` と存在しない `TLC_JAR` を指定して `scripts/verify.sh` を実行する。クリーンな状態で `Skipping TLC checks` が出ること、`specs/` に変更を作ると両検査が失敗して `verify failed` が出ることを確かめ、この運用でよければ完了にする。依存不足で TLC を省略して CI を成功させる運用が必要なら、省略条件と表示を見直す作業を起票する。
