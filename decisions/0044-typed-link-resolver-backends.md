---
status: current
---

# ADR 0044: リンク解決の共通 dispatcher と型付き backend

## 背景

build は in-memory map、resolve は DB query、dry 検証は実在 path を使う。独立した解決順序の実装は、self / tag / path / basename の分岐、vault escape 検査、link type 対応を各実装へ同期する負担と誤解決の危険を増やす。

ADR 0002 の独立実装は、二つしかない段階の抽象化コストを避ける判断だった。実装が三つに増えた段階で ADR 0021 が共通化した。共通化は維持するが、dry backend の一時 ID は利用側が必要とする path のためだけの変換になっていたため、本 ADR で現在の結果型を含めて判断を揃える。

## 判断と理由

- 解決順序と link type ごとの分岐は `resolveLinkWithBackend` が持つ。backend はストレージ固有の lookup だけを持つ。解決順序を変更したときに各実装を同期させる負担をなくすためである。
- 元ノート相対か Vault 相対かに基づく論理的な Vault 外の判定は `isLinkEscaping` に集約する。索引化の入口で除外することで、edge と増分 build の記録が同じ出現集合を使う。resolver は backend を呼ぶ前に同じ判定を適用する。resolve の CLI は外部参照を `link not found` として返す。索引に原文一致がない wikilink は、表内の alias として解釈した場合に Vault 外を指すときも `link not found` とする。表内の出現が索引から除かれた後に、表外の解釈で別の edge が選ばれることを防ぐためである。
- `linkResolverBackend[T]` は self、tag、path、basename の四つの lookup を持つ。build は map backend、resolve は DB backend、dry 検証は dry backend を使う。resolve のために全ファイルを読み込む案や、dry 検証を既存 backend の flag 分岐へ押し込む案は採らない。
- resolve の DB backend は path fallback が必要な時だけ、索引の note / asset パス一覧から build と同じ map を構築し、同じ path lookup を使う。alias が衝突する候補の構築順も build のパス順に揃え、node ID 順で選ばない。本文の再解析や filesystem 全走査は行わない。原文一致・行指定・self・tag・basename の経路には map 構築を追加せず、basename は DB lookup を維持する。
- 結果型だけを型パラメータとする。DB / build は実 node ID を返し、dry 検証は解決後の path を直接返す。dry は実在 note / asset だけを解決し、phantom / tag node を作らない。
- dry の一時 ID 採番と ID / path の双方向変換は持たない。利用側には path が必要で、ID の同一性や永続化は要求されていないためである。結果型を合わせるためだけの状態を増やさない。
- dry 検証の dispatcher を別に作る案は採らない。結果型の違いで解決順序を分けると、共通化で除いた同期負担が戻るためである。

## 帰結

backend の lookup を追加・変更する際に解決順序を複製しない。一方、dispatcher の変更は全 backend に波及し、build と resolve の完全な独立性は持たない。backend だけを読んでも解決順序は分からず、順序は dispatcher を読む必要がある。現在必要な三つの解決文脈のための構造であり、将来の backend 追加自体を決定するものではない。
