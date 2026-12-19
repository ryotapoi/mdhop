# リリース

版を切る・GitHub Release を公開する共通の手順は `release` skill に従う。本書はこのプロジェクト固有の事項だけを定める。

## 対象

- 途中のタグだけの版も、`CHANGELOG.md` と `CHANGELOG.ja.md` に個別の見出しで記録する。

## 版を切るときに同梱する更新

- `scripts/human-review.sh <前の tag>` を実行し、出た一覧を利用者と確認する。
- 対象の差分に基づき、`README.md`・`README.ja.md`、CLI ヘルプ、その他の文書の更新要否を確認し、必要な更新を行う。
- [外部依存のライセンス通知](licensing.md)に従って、通知を実際の依存・Go version に合わせる。
- `CHANGELOG.md` と `CHANGELOG.ja.md` に、未記載の各版を個別の見出しで追記する。項目は 1 文にし、利用者に見える変化だけを書く。内部の整理は、索引の作り直しなど利用者の操作が変わる場合だけ書く。
- `scripts/verify.sh` を通す。あわせて、前の版からの変更内容に対応する[変更時の検証](verification.md)の gate を通す。

## 公開

- 通知ファイルが対象タグに含まれ、配布するビルドの依存・Go version に合っていることを確認する。バイナリの配布物には `LICENSE` と `THIRD-PARTY-NOTICES.txt` を含める。
- Release 本文は、直前の GitHub Release 以降の主な変更の短い要約と、英語・日本語の CHANGELOG へのリンクとする。リンクは `main` ではなく今回のリリースタグのファイルに固定する。
