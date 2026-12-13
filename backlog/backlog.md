# Backlog

起票・完了項目の扱いは [開発手順](../docs/development.md) を参照する。

## タスク

### v0.33.1

- [ ] macOS の build が別綴りで指定された設定ファイルを索引で置き換えるのを防ぐ

  索引と設定ファイルに同じディレクトリエントリを指す Unicode の別綴りを指定し、同じ inode の別ハードリンクがあると、`F_GETPATH` がその別エントリ名を返す場合がある。build は設定と索引の衝突を見逃し、設定ファイルがあったパスを索引で置き換える。

  完了条件: macOS の `TestBuildRejectsAlternateConfigSpellings/combining-marks` の条件で、索引と設定のパスが同じエントリなら build を副作用前に拒否する。別のハードリンクを指定したときの挙動を維持し、OS が別エントリ名を返す場合も回帰テストで確かめる。変更範囲の見当は build の出力先衝突判定とテスト。
