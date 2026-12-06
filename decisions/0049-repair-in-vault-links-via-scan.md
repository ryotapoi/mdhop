---
status: current
---

# ADR 0049: repair は Vault 内の壊れた本文パスリンクをファイル走査で修復する

## 背景

repair には build 前や索引が古い状態でも、現在のファイルを基準に壊れたパスを直せることが必要である。Vault 外を指すリンクも著者が意図した参照として保存する。宛先が偶然 Vault 内のファイルと同名でも、別の参照先へ変更する根拠にはならない。

## 判断と理由

- repair は `disambiguate --scan` と同じファイル走査の方式を使う。書き換え候補を索引から探したり、mtime を照合したり、書き換え後の edge と mtime を索引へ登録したりする必要はない。索引から読み取るのは [ADR 0056](0056-persisted-wikilink-mode-and-index-build.md) のモードだけである。DB 方式だけでは build 前と古い索引に対応できず、二方式の併存は保守する修復経路が増える。
- Vault 内を指す本文の壊れた wikilink と inline Markdown リンクを修復する。Vault 外への参照は候補を探さず原文を保つ。frontmatter は YAML の意味を保つため、参照定義は使用箇所への波及を避けるため、修復対象から外す。
- wikilink は basename へ、Markdown は明示的な Vault ルート基準のパスへ書き換える。候補を一意に選べない場合は推測しない。

## 帰結

索引なしで実行できる。修復後に build して索引を作成または更新する。大規模な Vault でもファイル単位に読むため、build や `disambiguate --scan` と同様の走査コストを受け入れる。
