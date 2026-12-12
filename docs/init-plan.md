# Stumble — Initial Design

> Documentation Drift Detector for software repositories

- Status: Draft / 初期構想
- Scope: Documentation Drift Detection
- Project name: Stumble
- Updated: 2026-12-13

## 1. 背景

ソフトウェアの規模が拡大すると、`docs/` に蓄積された設計書・仕様書と実装の整合性を維持することが難しくなる。特に AI コーディングエージェントを用いた継続的な開発では、コードの変更速度に対してドキュメントの更新が追いつかないことがある。

主な問題は次のとおり。

- 実装変更に伴う関連ドキュメントの更新漏れ。
- 削除・改名されたファイル、関数、型、モジュールへの参照の残存。
- 実装から切り離された旧仕様や、陳腐化した説明の蓄積。
- ファイル単位の変更検査による過剰な警告。
- 複数言語を含むリポジトリでの解析方式の不統一。
- AI エージェントが古い仕様を参照し、誤った実装判断を行うこと。

この問題は広く観測されている。GitHub の上位 1000 プロジェクトを対象にした調査では、918 件中 265 件（28.9%）が現行版に古いコード要素への参照を含み、800 件中 658 件（82.3%）が履歴のどこかで含んでいた（Tan et al.、末尾の References 参照）。

Stumble は、既存の Markdown ドキュメントとソースコードの関連性を追跡し、両者の乖離や、整合性を再確認すべき箇所を検出する OSS を目指す。

## 2. 目的とスコープ

### 2.1 Goals

- 既存の Markdown を維持し、専用 DSL への移行を要求しない。
- ドキュメントのセクションとコードのシンボルを関連付ける。
- 現在の参照整合性と、承認済み状態からの変更を独立して検査する。
- LLM を必要としない決定論的なコアを提供する。同じ入力からは、実行環境によらず同じ診断を得る。
- コアの検査エンジンを変更せずに、言語アナライザーを追加・交換できる境界を持つ。
- 既定では解析対象をビルド・実行せず、依存取得やネットワークアクセスを行わない。
- 既存のリポジトリへ段階的に導入できる。
- CLI、CI/CD、AI コーディングエージェントから共通の診断結果を利用可能にする。
- 診断の根拠と対象範囲を明示し、人間が確認できるようにする。

### 2.2 Non-goals

初期段階では以下を対象外とする。

- 汎用的な Repository Consistency Engine への拡張。
- Linter、SAST、コンパイラ、テストランナーの代替。
- アーキテクチャ制約の強制や形式証明。
- 自然言語で記述された仕様の意味的な正しさの保証。
- ドキュメントの自動生成・自動修正・自動削除。
- 専用の Web UI、MCP サーバー、常駐サービス。

また、既存プロジェクトのフォーク、コードの移植・流用、統合は行わない（§3.3）。

## 3. 基本思想

### 3.1 二つの検査

Stumble は、相補的な二つの検査方式を共通の解析基盤上に実装する。

| 検査方式 | 比較対象 | 検出するもの |
|---|---|---|
| Reference Integrity | 現在のドキュメントと現在のコード。推定した参照については、過去に解決できた記録も用いる | 参照切れ、解決不能なシンボル、リンク切れ |
| Structural Drift | 承認済みの状態と現在の状態 | 関連コードのシグネチャ・実装の変更、関連セクションの変更 |

双方を独立した検査として扱い、同じインデックスと関連付けを再利用する。

### 3.2 判定の原則

- **変更は誤りと同義ではない。** Stumble は確認すべき箇所を検出するが、自然言語仕様の真偽を判定するものではない。
- **存在しないことだけでは参照切れと断定しない。** インラインコードの語がどのシンボルにも一致しないとき、削除されたシンボルなのか、最初からリポジトリのシンボルではなかったのか（一般的な語、設定キー、外部ライブラリの関数、説明用の架空の名前）は、現在の状態だけでは区別できない。参照の種類ごとの判定基準は §7 で定める。
- **診断のない結果は、文書が正しいことの保証ではない。** 解決できた参照が解決でき、承認済みの状態から変化がないことを示すだけである。

### 3.3 先行事例との位置付け

Stumble は完全に独立した OSS として実装する。drift などの既存プロジェクトから参考にするのは設計思想に限り、フォーク、コードの移植・流用、統合は行わない。

参考にした先行事例は次の二つである。以下は 2026-12 時点の各プロジェクトの README と設計文書に基づく。実際の検出性能は検証していない。

- **drift**: Markdown 文書をコードのファイルまたはシンボルに結び付け、結び付けた対象の変更を検出する CLI。関係と署名を `drift.lock` に保存する。署名は tree-sitter による正規化済み構文木のハッシュである。相対リンクの存在確認、逆引き、変更範囲を絞った検査、JSON 出力、再スタンプ時の確認ゲートを備える。永続インデックスを持たず、言語の追加は文法とクエリの追加で行う。
- **repowise**: コーディングエージェント向けのコードベース索引。その一機能として、文書内のパス、リンク、見出しアンカー、コマンド、シンボル名を検査する。シンボル名は存在しないだけでは指摘せず、文書の該当行が書かれた時点で定義されていたことを Git 履歴で確認できた場合に限る。

Stumble の Structural Drift は drift と同じ問題を扱うが、次の点で設計が異なる。

| 観点 | drift | Stumble |
|---|---|---|
| ドキュメント側の単位 | 文書ファイル | 見出しセクション |
| コード側の識別 | `path#Symbol` | ファイルパスに依存しないシンボル ID |
| 監視する指紋 | 対象ごとに一種類 | signature / body をリンクごとに選択 |
| ドキュメント側の変更 | 文書からは確認できていない | セクションの変更も検出し、暗黙に承認しない |
| 参照の扱い | 明示した結び付けと相対リンク | 文書内の参照を発見・解決し、記録する |
| 状態の区別 | 新鮮・陳腐化・リンク切れ | 未記録、未承認、解析不完全を正常と区別する |
| 言語解析 | tree-sitter による構文解析 | アナライザー境界。型解析や、別方式の解析も対象にできる |

この設計の代償として、Stumble はリポジトリ全体のシンボル索引、参照解決、アナライザー境界を持つ。drift は永続インデックスを意図的に持たない設計であり、Stumble はそれより多くの仕組みを抱えることになる。この複雑さに見合う価値があるかは、Phase 1 の受け入れ基準（§16）と試験運用で確かめ、見合わない仕組みは Stumble の設計の中で簡素化する。

## 4. 全体アーキテクチャ

```mermaid
flowchart TD
    DOC[Markdown documents] --> MD[Markdown parser]
    CODE[Source code] --> AR[Analyzer registry]
    AR --> GO[Built-in Go analyzer]
    AR --> EXT["External analyzers (Phase 2)"]
    GO --> IDX[Repository index]
    EXT --> IDX
    MD --> IDX
    IDX --> RES[Reference resolver / link discovery]
    LINKS["links.toml (explicit links)"] --> RES
    RES --> GRAPH[Documentation traceability graph]
    GRAPH --> RI[Reference integrity checker]
    GRAPH --> SD[Structural drift checker]
    LOCK["baseline.lock (recorded references, accepted states)"] --> RI
    LOCK --> SD
    RI --> DIAG[Diagnostics]
    SD --> DIAG
    DIAG --> OUT[CLI / JSON / CI]
    GRAPH --> CTX[Context queries]
```

各構成要素の責務は次のとおり。

| Component | Responsibility |
|---|---|
| Repository Scanner | 対象ファイル、言語、除外設定の取得。Git の状態は任意の付加情報 |
| Markdown Parser | 見出し、セクション、リンク、コードスパンなどの抽出 |
| Analyzer Registry | 言語の判定、アナライザーの選択・能力確認、結果の検証 |
| Language Analyzer | 言語固有のシンボル、構造、フィンガープリントの抽出 |
| Repository Index | 解析結果の正規化と検索。Phase 1 は実行のたびにメモリ上へ再構築する |
| Reference Resolver | ドキュメントからコードへの参照解決 |
| Traceability Graph | セクション、シンボル、関係と根拠の管理 |
| Baseline Manager | 記録済みの参照と承認済みの状態の読み書き・比較 |
| Checkers | 参照整合性・変更検査 |
| Diagnostics | 診断の正規化、抑制、出力、CI 用終了コード |

コアは個々の言語の AST 構造やコンパイラ API に直接依存しない。

## 5. 解析単位とデータモデル

### 5.1 Documentation sections

Markdown をファイルだけでなく見出しベースのセクションに分割する。セクションは、見出しと、次の見出し（階層を問わない）の直前までの本文で構成する。子セクションの本文は親に含めない。子セクションの修正が、親セクションに張られたリンクまで再確認の対象にしないためである。見出しのない文書や、最初の見出しより前の本文は、それ自体を一つの単位として扱う。各セクションについて、見出し階層、ファイルパス、ソース範囲、本文フィンガープリントを保持する。

```markdown
# Content Addressable Storage

## Hash Algorithm
SHA-256 is used for content addressing.

## Deduplication
`PutObject()` prevents duplicate objects.
```

この例では `Hash Algorithm` と `Deduplication` をそれぞれ独立した追跡対象とする。

セクション ID は、リポジトリ相対パスと、ルートからの見出し階層のスラッグ列で構成する。

```text
docs/storage.md#content-addressable-storage/hash-algorithm
```

- **スラッグ規則（規則バージョン 1、確定）**: 見出しの平文を取り出す（インラインの書式記号は除き、コードスパンの文字列、リンクテキスト、画像の代替テキストは残し、インラインの生 HTML は捨てる）。NFC に正規化し、Unicode の小文字化（GitHub と同じ）を行い、Unicode の文字・結合文字・数字・連結用句読点（`_` など）・空白・`-` 以外をすべて削除し、空白を一つずつ `-` に置き換える（連続する `-` は畳まない。GitHub と互換）。日本語などの非 ASCII 文字は保持する。例: `Hash Algorithm` → `hash-algorithm`、`` `PutObject()` の仕組み `` → `putobject-の仕組み`、`C++ & Go` → `c--go`。規則はバージョン管理し、セクション ID とアンカー解決（§7.4）で同じ関数を使う。
- **セクションの切り方**: 文書の直下にある見出し（ATX と setext）だけがセクションを分ける。引用やリストの中の見出しは分けない。見出しの親は、直前にある最も近い、レベルの小さい見出しとする（H1 の次が H3 なら H3 は H1 の子）。最初の見出しより前の本文（見出しのない文書は全体）は前文セクションとし、ID はパスだけとする。YAML front matter は見出しとして扱わない。
- **セクション ID**: リポジトリ相対パス + `#` + 見出しと祖先のスラッグを `/` でつないだもの。スラッグが空になる見出し（記号だけの見出しなど）と、同じ親の下で同じスラッグを持つ見出しは、その子孫とともに追跡対象にできない（下記）。
- **短縮形**: CLI の入力では、ファイル内で一意に定まる範囲で階層を省略できる（`docs/storage.md#hash-algorithm`）。`path#a/b` は、スラッグ列が末尾で `a/b` に一致するセクションのうち、ファイル内で一つに定まるものを指す。複数に一致する場合は曖昧として扱う。設定ファイルとベースラインには完全な ID を保存する。
- **同名見出しの重複**: 同じ親の下に同名の見出しが複数ある場合、出現順の番号で区別しない。番号は見出しの挿入でずれ、別のセクションへ黙って承認状態が引き継がれるためである。一意に定まらないセクションは追跡対象にできない。`links.toml` のリンクがそのようなセクションを指している場合は、セクションが存在しない場合と同じく `BROKEN_REFERENCE` として報告する。

セクションのフィンガープリントは正規化した本文から計算する。正規化では改行コード、行末の空白、段落内のソフト改行の差を吸収する。具体的には、CRLF/CR を LF にし、各行の行末の空白を除き、段落の行を一つの空白でつないで一行にし、連続する空行を一つにまとめ、前後の空行を除く。コードブロックの内容は行ごとにそのまま扱い、空行も保つ。ダイジェストは `sha256:` + `sha256("stumble-section-v1\n" + 正規化した本文)` の 16 進表記とする。レンダリング後の HTML は使わない。

見出しの改名や移動でセクション ID が変わった場合、黙って承認状態を引き継がない。`links.toml` のリンク定義を明示的に更新する。新旧の対応候補の提示は Phase 2 で扱う。必要に応じて、将来的に明示的な永続 ID を導入する。

### 5.2 Code symbols

アナライザーは、言語固有の構造を共通モデルに変換する。

- Symbol ID: 言語、パッケージ・モジュール、完全修飾名、必要な識別子。
- Kind: function, method, type, constant, module, etc.
- Source location: リポジトリ相対パスとソース範囲。
- Visibility / signature: アナライザーが取得可能な場合。
- Fingerprints: 対応する種類とアルゴリズムのバージョン。
- References / dependencies: 解決先、関係の種類、解決状態（アナライザーが対応する場合）。

行番号、ファイルパス、関数本体のハッシュをシンボル ID に使用しない。通常のコード変更やファイル移動で追跡対象が別物にならないようにする。改名などで ID の継続性を確定できない場合は再確認を要求する。

ID の文法は、名前空間・型・メソッド・値を区別でき、オーバーロードを持つ言語では引数プロファイルなどの識別子を加えられるものにする。Go にはオーバーロードがないため、Go だけを基準に設計すると不足しやすい。そこで SCIP のシンボル文法のうち、名前空間と記述子（descriptor）の部分を取り入れる。確定した文法は次のとおり（作業項目 3）。

```text
<language>:<namespace>:<descriptors>
```

- **language**: アナライザーが宣言する言語 ID（Go は `go`）。
- **namespace**: その言語のパッケージ・モジュールの名前。Go ではインポートパス（`example.org/stumble/internal/storage`）。
- **descriptors**: SCIP の記述子の接尾辞を連ねたもの。

| 対象 | 記述子 | 例 |
|---|---|---|
| 型（構造体、インターフェース、エイリアスを含む） | `Name#` | `Store#` |
| 関数 | `Name().` | `ComputeHash().` |
| メソッド（値レシーバー・ポインターレシーバーを区別しない） | `Type#Name().` | `Store#Put().` |
| 定数・変数 | `Name.` | `MaxSize.` |
| 構造体のフィールド | `Type#Field.` | `Store#Root.` |
| インターフェースのメソッド | `Type#Name().` | `Reader#Read().` |

- SCIP の曖昧さ解消子（`Name(+1).`）は、オーバーロードを持つ言語（Ada など）のために予約する。Go は使わない。Phase 2 で、二つ目の言語の実装とともに確定する。
- 識別子が `[A-Za-z0-9_$+-]` の外の文字を含む場合は、SCIP と同じくバッククォートで囲む（`` `日本語`. ``）。
- 型パラメーターは ID に含めない。Go では型パラメーターを持つ型や関数も、名前だけで識別できるためである。
- SCIP のシンボル文字列そのもの（scheme、manager、package 名、version を含む形）は採用しない。ID が短く保たれ、リリースのたびに変わらないようにするためである。SCIP への変換が必要になれば、`links.toml` の ID はそのまま使い、出力時に補う。
- ID は、コアが解析しない不透明な文字列として扱う。文書中の参照との照合には、アナライザーが返す `lookup_names`（`Name`、`Type.Name`、`pkg.Type.Name` など）だけを用いる。

同じ ID に複数の定義がある場合（ビルド条件ごとの実装など）は、一つのシンボルの変種として扱う。フィンガープリントはすべての変種から計算し、実行環境で選ばれる一つに依存させない（§8）。

### 5.3 Traceability graph

グラフは Markdown セクションからコードシンボル・ファイルへの関係を中心とする。

```mermaid
flowchart LR
    D1[docs/storage.md#hash-algorithm] -->|describes| S1[ComputeHash]
    D2[docs/storage.md#deduplication] -->|references| S2[PutObject]
```

| Node kind | Description |
|---|---|
| document | Markdown ファイル |
| section | Markdown セクション |
| file | ソースファイル |
| symbol | コードのシンボル |

| Edge kind | Description |
|---|---|
| contains | 文書とセクション、ファイルとシンボルの所属関係 |
| references | 文書内のコード・ファイルへの参照 |
| describes | 特定の実装を説明する、変更追跡の対象となる関係 |
| calls / depends_on | アナライザーが解決したコード間の関係（任意能力、Phase 3） |

リンクには出所、根拠となるテキスト範囲、解決状態、監視するフィンガープリントの種類、記録・承認の状態を持たせる。

`references` が存在するだけでは、当該セクションがシンボルの振る舞い全体を説明するとは限らない。`references` は参照整合性の対象、`describes` は変更追跡の対象として区別する。

## 6. 言語別アナライザーの設計

### 6.1 Principles

言語別アナライザーは Stumble の中核から独立させる。言語追加のためにコアの検査エンジンを変更する必要がない設計を目指す。

- Tree-sitter ベースの汎用解析と、言語固有のコンパイラ・型解析をどちらも採用できる。
- AST ノードや言語固有の内部表現を境界の外に露出させない。
- アナライザーごとの対応能力を宣言し、未対応の解析を正常扱いしない。
- 解析には二つのモードを設ける。
  - **syntactic**（既定）: 構文解析のみ。ビルド、依存取得、ネットワークアクセスを行わない。
  - **precise**（明示的に有効化）: 型・参照の解決を行う。言語によっては依存の解決が必要になる。
- 境界の契約をバージョン管理する。

### 6.2 段階的な導入

アナライザーの境界は二段階で導入する。

- **Phase 1**: コアと同じプロセス内のインターフェースとして実装する。受け渡すデータは §6.6 の正規化モデルに限定し、後で外部プロセスへ移しても形が変わらないようにする。
- **Phase 2**: 外部実行ファイルを子プロセスとして起動する方式を追加する。性質の異なる二つ目のアナライザーを実装し、契約が二つの実装で成り立つことを確認してからプロトコルを固定する。

一つの実装だけからプロトコルを固定すると、その言語に合わせた形になる。Phase 1 では、契約の検証用に単純なテスト用アナライザーを併せて用意する（§16）。

外部プロセス方式の通信には、標準入出力上のバージョン付き JSON Lines プロトコルを用いる。以下は設計提案であり、詳細な仕様は Phase 2 で確定する。

```mermaid
flowchart LR
    CORE[Stumble core] --- GO[Built-in Go analyzer]
    CORE <-->|Versioned JSON Lines| P2[stumble-analyzer-ada]
    CORE <-->|Versioned JSON Lines| P3[Third-party analyzer]
```

共有ライブラリ方式と比較し、言語・ABI への依存を抑えやすく、アナライザー単位の障害処理やタイムアウト管理が可能である。反面、起動コストや IPC のオーバーヘッドが発生するため、ファイル単位で毎回起動せず、一回の解析セッションでバッチ処理する。

### 6.3 Trust model

サブプロセスはセキュリティ上のサンドボックスではない。外部アナライザーは任意コードを実行できる。

- リポジトリ内の設定（`.stumble/config.toml`）は、アナライザーを**名前**で指定するだけとし、実行ファイルのパスやコマンドを持たない。
- 名前から実行ファイルへの対応付けは、リポジトリの外（利用者の設定、または CI の設定）に置く。プルリクエストがリポジトリ内の設定を書き換えても、実行されるコマンドは変わらない。
- 対応付けのない名前は実行せず、`ANALYSIS_INCOMPLETE` とする。
- 組み込みアナライザーは対応付けを必要としない。
- precise モード（§6.1）も同じ扱いとする。リポジトリ内の設定は precise を要求できるが、有効になるのは利用者または CI の設定で許可した場合に限る。許可がなければ syntactic で解析し、`ANALYSIS_INCOMPLETE` を報告する。
- CI ではバージョン・実行環境の固定と権限の最小化を行う。

```toml
# ~/.config/stumble/analyzers.toml — リポジトリの外に置く（Phase 2、提案）
[analyzers.ada]
command = "/usr/local/bin/stumble-analyzer-ada"
```

### 6.4 Capability negotiation

```json
{
  "protocol_version": 1,
  "analyzer": "go",
  "analyzer_version": "0.1.0",
  "languages": ["go"],
  "extensions": [".go"],
  "mode": "syntactic",
  "capabilities": {
    "symbol_index": true,
    "signature_fingerprint": true,
    "body_fingerprint": true,
    "dependency_graph": false,
    "type_resolution": false
  },
  "fingerprint_schema_version": 1
}
```

コアはアナライザーとの互換性を確認し、解析能力に応じて検査を有効化する。未対応・部分解析・解析失敗は、参照切れとは区別した診断として報告する。

### 6.5 Protocol operations

外部プロセス方式（Phase 2）の操作は次のとおり。

| Operation | Purpose |
|---|---|
| `initialize` | プロトコル・バージョン・能力の交換 |
| `analyze` | 対象ファイルまたはパッケージの解析 |
| `shutdown` | 解析セッションの終了 |

リクエスト ID、応答、構造化エラー、部分解析の状態を定義する。標準出力はプロトコル専用、標準エラー出力はログ専用とする。タイムアウト、応答サイズ、並列数をコア側で制御する。

解析要求にはリポジトリルート、対象パス、解析モード、解析オプションを含める。言語によってパッケージ全体のコンテキストが必要になるため、単一ファイル解析を必須にしない。

### 6.6 Normalized analyzer output

以下は Phase 1（作業項目 3）で確定した出力の形である。プロセス内・外部プロセスのどちらでも同じモデルを用いる。実装は `internal/analyzer` にあり、すべての型が JSON にそのまま変換できる（インターフェースや関数を持たない）。外部プロセス方式（Phase 2）のプロトコルは、この形を変えずに載せる。

```json
{
  "status": "complete",
  "mode": "syntactic",
  "symbols": [
    {
      "id": "go:example.org/stumble/internal/storage:ComputeHash().",
      "name": "ComputeHash",
      "kind": "function",
      "namespace": "example.org/stumble/internal/storage",
      "package_name": "storage",
      "exported": true,
      "callable": true,
      "lookup_names": ["ComputeHash", "storage.ComputeHash"],
      "definitions": [
        {"path": "internal/storage/hash.go", "range": {"start_line": 12, "end_line": 14}}
      ],
      "fingerprints": {
        "signature": "sha256:<signature-digest>",
        "body": "sha256:<body-digest>"
      }
    }
  ],
  "diagnostics": [],
  "skipped": []
}
```

- `status` は `complete`、`partial`、`failed`。`partial` は一部のファイルを解析できなかったこと、`failed` は解析そのものに失敗したことを示す。どちらも `ANALYSIS_INCOMPLETE` として報告され、参照切れや成功とは区別される（§10）。
- `kind` は `function`、`method`、`type`、`constant`、`variable`、`field`。インターフェースのメソッドは `method`、構造体のフィールドは `field` で、`container` に所有する型の名前を持つ。
- `lookup_names` は、コアが文書中の参照テキストと照合する完全一致の文字列である。言語に依存しない。コアは ID を解析しない。Go では、トップレベルの宣言が `Name` と `pkg.Name`、メソッドが `Name`、`Type.Name`、`pkg.Type.Name`、フィールドとインターフェースのメソッドが `Type.Member` と `pkg.Type.Member` である（メンバーは裸の名前では解決しない）。
- `definitions` は、同じ ID の定義をすべて含む（§5.2 の変種）。各定義は、リポジトリ相対パスと 1 始まりの行範囲（宣言の最初のトークンから最後のトークンまで。ドキュメントコメントは含めない。グループ化された宣言の中の仕様は、その仕様だけ）を持つ。
- `skipped` は、解析対象としなかったファイルとその理由（例: `foreign_package`）で、診断ではない。`diagnostics` は解析できなかった箇所（`path` と `message`）で、`partial` の理由になる。
- 出力は決定論的でなければならない。`symbols` は ID の昇順、`definitions` はパス、行の順、`diagnostics` と `skipped` はパスの順に並べ、入力ファイルの順序に依存しない。
- アナライザーは、境界を通る情報として正規化モデル、能力の宣言（§6.4）、アナライザーの選択だけを受け取り、返す。リポジトリのファイルは、コアが渡す `io/fs.FS`（リポジトリルートを根とする）を通してだけ読み、絶対パスやプロセスの環境には触れない。

コアは `analyzer.Validate` で、出力の形式、ID の一意性と言語の接頭辞、定義のパスと範囲の正当性、フィンガープリントのキーと宣言した能力の整合を検証する。不正な出力は `failed` として扱う。適合テスト（`internal/analyzer/analyzertest`）は、これに加えて、同じ入力に対する結果の一致、入力ファイルの順序への非依存、JSON の往復による不変性、行範囲がファイルの行数に収まることを検証する。Go アナライザーとテスト用アナライザーは、同じ適合テストを通る。

### 6.7 Go analyzer

最初のリファレンス実装は Go とし、コアに組み込む。

**syntactic モード（既定、Phase 1）** は標準ライブラリの `go/parser` と `go/ast` だけを用い、`go` コマンドを起動しない。

- インポートパスは `go.mod` のモジュールパスとディレクトリから求める。
- ビルド制約に関係なく、すべての `.go` ファイルを読む。`hash_linux.go` と `hash_windows.go` が同じ関数を定義する場合、§5.2 の変種として扱う。
- シグネチャは記述どおりの構文から計算し、型エイリアスやインポートの解決を行わない。
- パッケージをまたぐ参照や呼び出し関係は解決しない（`dependency_graph`、`type_resolution` は `false`）。

シンボル ID と signature / body のフィンガープリントは、このモードで得られる。

**対象範囲（作業項目 3 で確定）**

- `_test.go` ファイルは解析しない。文書がテストファイルをパスで参照した場合は、通常のパス参照として解決される（シンボルの解析とは無関係）。
- ディレクトリごとに、パッケージを一つ選ぶ。宣言しているテスト以外のファイルが最も多いパッケージ名とし、同数のときは辞書順で最小の名前とする。別のパッケージを宣言するファイル（`//go:build ignore` を付けた `package main` のスクリプトなど）は解析せず、`skipped`（理由 `foreign_package`）として数える。診断にはしない。
- `init` 関数と、`_` で宣言されたものはシンボルを作らない（`init` は複数あってよく、名前で参照できない）。
- ディレクトリ名が `testdata`、`vendor`、または `.` か `_` で始まるものは、設定の除外に関係なく解析しない。
- シンボルにするのは、トップレベルの関数、メソッド（値レシーバーとポインターレシーバーを区別しない）、型（エイリアスとインターフェースを含む）、定数、変数、構造体のフィールド、インターフェースのメソッドである。フィールドとインターフェースのメソッドは、`Type.Member`（および `pkg.Type.Member`）でだけ解決し、裸の名前では解決しない。
- 構文エラーのあるファイルはシンボルを作らず、診断を付けて `partial` とする。
- precise モードは Phase 1 では常に syntactic にフォールバックし、`ANALYSIS_INCOMPLETE` を報告する（§6.3）。

**複数モジュール**

- 除外されないディレクトリにある `go.mod` は、すべてモジュールのルートとする。ファイルは、最も近い祖先の `go.mod` に属する。インポートパスは、モジュールパスにルートからの相対ディレクトリを足したものである。
- 入れ子のモジュールは、外側のモジュールから除外される（外側のモジュールのシンボルにならない）。
- `go.work` は無視する。`go.mod` は `module` 指令だけを読む。
- どの `go.mod` にも属さない `.go` ファイルは解析せず、ディレクトリごとに診断を付けて `ANALYSIS_INCOMPLETE`（`partial`）とする。

**precise モード（明示的に有効化、Phase 2）** は `go/packages` による型解析を用いる。`go/packages` は既定で `go` コマンドに処理を委ねる。`go` コマンドは既定の設定で、必要なモジュールやツールチェーンを自動的にダウンロードする。また `GOPACKAGESDRIVER` 環境変数で指定された外部ドライバーを使用する。このため precise モードでは次を守る。

- `GOTOOLCHAIN=local` と `GOPROXY=off` を設定する。
- 外部ドライバーを使用させない。無効化の方法は実装時に確認する。
- 依存が手元に揃っていない場合は取得せず、`ANALYSIS_INCOMPLETE` とする。
- 解析対象のビルド構成（OS、アーキテクチャ、ビルドタグ）を設定で固定し、実行環境の既定値に依存させない。

### 6.8 Language roadmap

二つ目以降の候補は Ada/SPARK、Rust、TypeScript/JavaScript、Python など。Tree-sitter を利用するアナライザーも追加できるが、構文解析だけでは完全な型・シンボル解決ができない場合がある。各アナライザーが対応範囲を明示する。

Ada/SPARK は WhiteRoom のような複数言語のリポジトリを想定した候補であり、MVP の必須要件とはしない。サブプログラムのオーバーロードを持つため、シンボル ID の設計を検証する二つ目の実装として適している。

## 7. 参照解決とリンク発見

Markdown AST から参照を抽出し、Repository Index と照合する。参照は、判定の基準によって二種類に分ける。

| 種類 | 対象 | 判定の基準 |
|---|---|---|
| 明示参照 | Markdown の相対リンク（ファイル・アンカー）、`links.toml` のリンク | 現在の状態だけで判定する。解決先がなければ参照切れである |
| 推定参照 | インラインコード。パス形式（`internal/storage/hash.go`）とシンボル名形式（`storage.ComputeHash`、`ComputeHash()`） | 一度解決できた事実を記録し、記録済みの解決先が消えたときに参照切れとする。パス形式には下記の追加規則がある |

インラインコード（コードスパン）は、前後の空白を除いた内容が次のいずれかの形式に当たる場合だけ、参照として抽出する（抽出規則の版 1）。Markdown リンクの本文に含まれるコードスパンは抽出しない（リンクそのものが参照である）。

- **パス形式**: 空白を含まず `/` を含み、行番号の接尾辞（`:<行>`、`:<行>-<行>`、`#L<行>`）を除いた先頭のセグメントが、リポジトリルートまたは文書のディレクトリに実在するもの。`./` または `../` で始まるものは、先頭のセグメントを問わずパス形式とする。パスはリポジトリルートからと文書のディレクトリからの両方で解決を試みる。`application/json`、`owner/repo`、`GET /api/users` は、先頭のセグメントが実在せず、または空白を含むため、これに当たらない。
- **ファイル名形式**: `/` を含まず、`name.ext` の形で、拡張子 `.ext` を持つファイルがリポジトリに存在するもの。拡張子のないファイル（`Makefile`）やドットで始まるファイル（`.gitignore`）は、同名のファイルが存在する場合に限る。
- **シンボル名形式**: ASCII の識別子（英数字と `_`。数字で始まらない）から成る次のいずれか。
  - 修飾名: 識別子を `.` でつないだもの（`storage.ComputeHash`、`Store.Put`、`x.y.Z`）。
  - 呼び出し形式: 識別子または修飾名に、つり合いのとれた引数リストを付けたもの（`ComputeHash()`、`ComputeHash(data)`）。`(*Store).Put` のようなレシーバー付きの形は `Store.Put` として読む。
  - 単独の識別子: 2 文字以上で、大文字・数字・`_` のいずれかを含むもの（`ComputeHash`、`SITE`、`MaxSize2`）。

次のものは参照ではなく、抽出しない。

- 小文字の ASCII 英字だけの単独の語（`legacy`）、括弧を含まず各セグメントが小文字の ASCII 英字だけのドット区切り（`seo.noindex`）、1 文字の名前（`x`）。一般的な語や HTML の属性が、非公開のシンボルと偶然一致するためである。
- `...` を含むもの（Go のパッケージパターン `./internal/store/...`）、および `*` `?` `[` `]` `{` `}` `<` `>` を含むもの、URL の形でなく `://` を含むもの。プレースホルダーであり、パスではない。
- 空白を含むもの（呼び出し形式の引数リストを除く）、および日本語の文など、上記のどの形式にも当たらないもの。

次のものは検査せず、件数だけを報告する（`skipped`）。URL（`https://…`、`mailto:` など）、リポジトリの外を指すパス（絶対パス、`~/`、ルートより上へ出る `../`）、除外設定に一致するパス。

パス形式の参照は、未記録でも現在の状態だけで判定する。先頭のディレクトリが実在する以上、その下に対象がなければ参照切れと判断できるためである。先頭のディレクトリごと削除された場合は、記録があれば検出できる。

本書で「信頼できる参照」とは、明示参照、記録済みの推定参照、およびパス形式の推定参照を指す。

抽出の方針は次のとおり。

| Reference | Strategy |
|---|---|
| Markdown の相対リンク | ファイル・アンカー解決 |
| `internal/storage/hash.go` | パスの完全一致。リポジトリルートまたは文書の位置からの相対パスとして解決する |
| `storage.ComputeHash` | 名前空間・シンボル検索 |
| `ComputeHash()` | 関数候補の解決 |
| `ComputeHash` | 単独の識別子。名前の完全一致で検索（通知の扱いは下記） |
| `hash.go` | ファイル名の一意な一致 |
| コードブロック | 対応言語の解析（Phase 3） |
| 自然言語による機能説明 | `links.toml` による明示的なリンク |

日本語の文書では語の区切りに空白を期待できないため、地の文から識別子を推定せず、コードスパンとリンクだけを抽出対象とする。

解決は次の規則で行い、言語固有の知識を持たない。

- パス形式: リポジトリルートからの相対パスと、文書のディレクトリからの相対パスの両方を試す。どちらか一方だけが実在すれば解決、両方が実在して異なれば曖昧、どちらもなければ未解決とする。
- ファイル名形式: 文書と同じディレクトリのファイルを優先し、なければ基本名（ディレクトリを除いた名前）の一意な一致で解決する。基本名が複数あれば曖昧、なければ未解決とする。
- シンボル名形式: アナライザーが返す検索名（§5.2 の `lookup_names`）との完全一致で解決する。呼び出し形式は呼び出せるシンボル（関数・メソッド）だけを対象とする。候補が一つなら解決、複数なら曖昧、なければ未解決とする。シンボル ID の構文は解釈しない。
- 同じ文書で同じテキスト（同じ形式）は、一つの参照として一度だけ診断し、すべての行番号を併記する。

単独の識別子（`Commit`、`SITE`、`Update`）は、一意に解決できない場合（曖昧、未解決）に個別の診断を出さず、件数だけを要約に出す（文書とテキストの組ごとに一件。JSON の `summary.unreported_bare_identifiers`、§13.1）。一意に解決できる場合は他の形式と同じく扱う。この扱いは、一般的な語が文書内の別の概念として使われ、シンボルと偶然一致する割合が高いことによる（Phase 0 の測定、[`phase0-results.md`](phase0-results.md) §4.1、§5.2、§5.3）。

Phase 0 で whiteroom（文書 32 ファイル、8876 行）に適用した結果、記録前の通知（UNRESOLVED、AMBIGUOUS、UNRECORDED の合計）は、本節を修飾なしで適用した場合に 16730 件、小文字の語を除くと 7924 件、単独識別子の通知を止める本規則で 2514 件になった。記録後に残る通知は、それぞれ 13009 件、5883 件、473 件である。

### 7.1 解決状態と診断

解決結果には次の状態を持たせる。

- `resolved`: 一意かつ根拠のある参照解決。
- `ambiguous`: 複数候補が存在する。
- `unresolved`: 解決先を特定できない。
- `unsupported`: 対象言語・参照種別の解析能力が不足する。

| 状態 | 明示参照 | 推定参照 |
|---|---|---|
| `resolved` | 正常 | 記録済みなら正常。未記録なら `UNRECORDED_REFERENCE` |
| `ambiguous` | 発生しない | 修飾名・呼び出し形式・ファイル名形式・パス形式は `AMBIGUOUS_REFERENCE`。単独の識別子は個別に通知せず、件数だけを数える |
| `unresolved` | `BROKEN_REFERENCE` | 記録済みの解決先が消えた場合と、パス形式の場合は `BROKEN_REFERENCE`。それ以外で一度も解決できていなければ、修飾名・呼び出し形式・ファイル名形式は `UNRESOLVED_REFERENCE`、単独の識別子は個別に通知せず、件数だけを数える |
| `unsupported` | `ANALYSIS_INCOMPLETE` | `ANALYSIS_INCOMPLETE` |

### 7.2 参照の記録

推定参照が一意に解決できたとき、その事実（文書、参照テキスト、解決先のシンボル ID またはパス）を `stumble record` で `baseline.lock` に記録する。`check` は記録を書き換えない。

- 記録は「この記述はこのシンボルを指していた」という事実の保存であり、内容をレビューしたという主張ではない。変更追跡の承認（§9）とは別の操作である。
- 記録済みの参照は、テキストの再解決ではなく、記録した解決先 ID の存在で判定する。後から同名のシンボルが増えても曖昧にならない。
- `record` が記録を取り除くのは、文書から参照テキストがなくなった場合だけである。解決先が消えた記録を取り除いたり、別の解決先へ付け替えたりしない。そうしなければ、`record` の実行で `BROKEN_REFERENCE` を消せてしまう。
- 記録した解決先が消え、同じテキストが別のシンボルへ一意に解決できる場合（パッケージの移動など）も `BROKEN_REFERENCE` とし、新しい候補を提示する。付け替えは `record --update` で対象を指定して行う。
- 記録の範囲（確定）: `record` は、一意に解決できた推定参照をすべて記録する。パス形式・ファイル名形式・修飾名・呼び出し形式・単独の識別子のいずれも対象である。曖昧な参照と未解決の参照は記録しない。抑制された参照（§10.1）も記録しない。
- 記録済みの参照は、そのテキストが文書内のコードスパンとして残っている限り、そのスパンが抽出規則（§7）の形式に当たらなくなっても、記録した解決先で判定する。たとえばパス形式の参照 `internal/store/x.go` を記録したあと `internal/` ごと削除すると、スパンは先頭のセグメントが実在しないためパス形式に当たらなくなるが、記録があるため `BROKEN_REFERENCE`（解決先 `internal/store/x.go` が存在しない）として検出する。`record` が記録を取り除くのは、文書が走査されなくなった場合、またはそのテキストのコードスパンが文書に一つも残っていない場合だけである。
- Phase 0 の測定（[`phase0-results.md`](phase0-results.md) §5.3 項目 1）ではパス形式を自動記録の対象から外していたが、Phase 0 のチェックポイント（2026-12-13）で変更した。パス形式も記録することで、先頭のディレクトリごとの削除を検出できるためである。
- 記録は Git がなくても機能する。

この方式には限界がある。導入時点ですでに解決できない推定参照は、過去に何を指していたかを確認できないため、`BROKEN_REFERENCE` にはならず `UNRESOLVED_REFERENCE` に留まる。Git 履歴を用いた補完（文書の該当行が書かれた時点での定義の確認）は Phase 3 で検討する。

### 7.3 リンクの出所

リンクの出所は `explicit`（`links.toml` に記述）、`discovered`（文書から抽出）で区別する。発見した参照をインデックスへ反映すること、記録すること、変更追跡の対象として承認することは、それぞれ別の操作とする。曖昧な候補は利用者に提示する。

Markdown に独自記法を必須にせず、外部のリンク定義ファイル（`links.toml`）で関係を指定できるようにする。

### 7.4 アンカーの解決（作業項目 2）

Markdown ファイルへのリンク、および同じ文書内の `#frag` リンクでは、フラグメントが対象ファイルに存在するかを検査する。

- フラグメントはパーセントデコードし、NFC に正規化する。
- 対象ファイルのアンカーは、GitHub 方式の平坦なアンカー（各見出しのスラッグ。同じスラッグの二つ目以降には出現順に `-1`、`-2`、… を付ける）と、そのファイルの生 HTML にある `id`/`name` 属性の値である。
- 照合は完全一致を先に行い、なければ大文字小文字を区別しない比較を行う。
- Markdown 以外のファイル（`hash.go#L12` など）やディレクトリへのリンクのフラグメントは検査しない。
- アンカーが存在しなければ `BROKEN_REFERENCE` とする。メッセージは ``Anchor `#<frag>` not found in <path>.`` とする。

## 8. フィンガープリントと変更追跡

コードのテキスト全体のハッシュだけでなく、言語アナライザーが生成した正規化済みの構造を種類別にハッシュ化する。

| Fingerprint | Meaning |
|---|---|
| signature | 引数、戻り値、型、言語固有の宣言構造 |
| body | 関数本体・実装構造 |
| dependencies | 解決できた直接依存関係（任意、Phase 3） |
| section | Markdown セクションの正規化本文 |
| file | シンボル解析できない場合の明示的なフォールバック |

コメントや整形だけの変更を無視するかどうかは、言語ごとの意味を考慮する。ディレクティブや意味を持つコメントなどを誤って除外してはならない。正規化規則はバージョン管理する。Go の規則は §8.4 に確定した形で記す（フィンガープリントスキーマ 1、作業項目 4）。

例えば `sha256.Sum256(data)` が別のハッシュ処理に変わった場合、シグネチャが不変でも本体フィンガープリントの変更を検知できる。ただし、変更が仕様に影響するかはレビューで判断する。

### 8.1 監視対象の選択

リンクごとに監視対象を選択可能にする。既定は `signature` とし、`body` は明示的に指定する。本体のフィンガープリントは内部のリファクタリングでも変化するため、既定で監視すると再確認の要求が多くなり、承認が形骸化する。アルゴリズムそのものを説明するセクションなど、実装の変更が説明に直結する箇所に限って `body` を指定する。

既定値の妥当性は、実リポジトリの履歴で変化の頻度を測定して確認した（§15 Phase 0）。

Phase 0 の測定結果は、既定を `signature` とする案を支持する。first-parent の履歴を再生した二つの Go リポジトリ（whiteroom 92 遷移、caddy 2838 遷移）で、再確認の要求のおよそ 78% は body のみの変更だった。`watch=[signature, body]` の要求数は `watch=[signature]` の 4.2 倍から 5.6 倍である（全シンボル: whiteroom 4.68、caddy 4.66）。whiteroom の文書から参照されるシンボル 515 件に限っても、要求が出るコミットは `signature` で 16%、`signature` + `body` で 39% だった。測定の方法と全体の数値は [phase0-results.md](phase0-results.md) にある。

**既定の `signature` は確定した**（利用者が Phase 0 の結果を確認して確定、2026-12-13）。

定数と変数の値（初期化式）は body に分類される（§8.4）。したがって `signature` だけを監視するリンクは、定数や変数の値の変更を検知しない。既定のタイムアウトのように、定数・変数の値を説明するセクションのリンクは、`watch = ["body"]`（または `watch = ["signature", "body"]`）を指定して `body` を監視する。

### 8.2 環境に依存しない決定性

ベースラインは開発者の環境で書かれ、CI で比較される。同じソースからは、次の違いによらず同じフィンガープリントとシンボル集合を得ることを要件とする。

- OS、アーキテクチャ、ビルドタグの既定値。
- 言語ツールチェーンとアナライザーのパッチバージョン。
- 改行コード、パス区切り、ファイルの列挙順。

フィンガープリントは整形ツールの出力ではなく構文構造から計算し、ツールのバージョンによる整形の違いを持ち込まない。

### 8.3 スキーマの移行

アナライザーやフィンガープリントスキーマの変更時に、異なる方式のハッシュを直接比較しない。ただし、スキーマ更新のたびに全リンクの再承認を求めると、一斉承認が常態化する。そのため機械的な移行を用意する（`stumble migrate`、Phase 2）。

- 現在のソースを旧スキーマで計算し、承認済みのダイジェストと一致するリンクは、現在の状態がレビュー済みの状態である。新スキーマのダイジェストへ機械的に書き換える。
- 一致しないリンクは、旧スキーマの下でもすでに STALE である。書き換えず、通常の再確認を要求する。

この移行のため、一世代前のスキーマの正規化規則を実行できる状態で保持する。

### 8.4 Go の正規化規則（フィンガープリントスキーマ 1）

Go アナライザー（`internal/analyzer/goanalyzer`）は、すべてのシンボルに `signature` と `body` を付ける。ダイジェストは、構文木（`go/ast`）を手書きの規則で正規化したバイト列から計算する。`go/printer`、`go/format`、ソースの生のテキストは使わない。ダイジェストは `sha256:` + 小文字 16 進 64 文字で、ハッシュの入力は `stumble-go-v1\n<種別>\n` で始める（`<種別>` は `signature`、`body`、変種の結合では `signature-set`、`body-set`）。これらの規則は、フィンガープリントスキーマ 1 として版管理する。規則を変える場合はスキーマ版を上げ、§8.3 の移行の対象とする。

**正規化**

- 構文木のノードの種別、識別子、演算子のトークン、リテラルの原文を、長さ付きの文字列で入れ子の形に直列化する。コメント、ドキュメントコメント、空白、位置は含めない。同じ構文木は、整形の違い（`gofmt` の前後、改行、インデント、末尾のカンマ）によらず同じバイト列になる。`a, b int` と `a int; b int` のように同じ意味を異なる形で書いた構造体のフィールドと型パラメーターも、名前ごとに一つに展開して同じ列にする。
- 入力の CRLF は LF にそろえてから解析する。
- 意味を持つコメントは signature に含める。宣言のドキュメントコメントにある `//go:<名前>`、`//export <名前>`、`//extern <名前>` の行（行末の空白は除く）と、ファイルの `//go:build` 式（`go/build/constraint` で正規化した文字列。`//go:build` がなければ `// +build` の行）である。ファイルのビルド制約は、そのファイルで定義されるすべてのシンボルの signature に含める。`//nolint` や `//lint:` などのリンターの指示、cgo のプリアンブルは追跡しない。
- 直列化が対応していない構文木のノード（将来の Go が加えるもの）に出会った場合は、そのファイルのシンボルを作らず、診断を付けて `partial` とする。誤ったダイジェストは作らない。

**種類ごとの signature と body**

| 対象 | signature | body |
|---|---|---|
| 関数・メソッド | レシーバーの基底型とポインターか否か、型パラメーター（制約を含む）、引数と戻り値の型。引数名と戻り値名は含めない | 関数本体（本体のない宣言は「本体なし」） |
| 型（エイリアス、インターフェースを含む） | body と同じ内容から、エクスポートされていない構造体フィールドとそのタグを除いたもの。ただし除くのは型宣言の直下の構造体だけで、入れ子の無名構造体は除かない | 型宣言全体（型パラメーター、エイリアスか否か、フィールド、タグ、埋め込みフィールド、インターフェースの要素を含む型式のすべて） |
| 定数・変数 | 宣言された型（なければ「型なし」）。暗黙の繰り返しの定数は、継承した型 | 初期化式。暗黙の繰り返しの定数は、継承した式に加え、式が `iota` を使う場合はグループ内の位置。値は body であり、signature には含めない |
| 構造体のフィールド、インターフェースのメソッド | 型（とタグ） | 型（とタグ） |

- 定数・変数の値は body に分類するため、`signature` だけを監視するリンクは値の変更を検知しない。値を説明するリンクは `body` を指定する（§8.1）。
- `iota` を使う定数のグループに宣言を挿入すると、後続の定数の位置が変わるため、それらの body が変わる。
- ブランク識別子（`_`）で宣言されたもの、`init`、テストファイルは対象外（§6.7）。

**変種**

同じシンボルが複数のファイルで定義される場合（ビルド制約ごとの実装、§5.2）は、定義ごとにダイジェストを計算し、ダイジェストの文字列を昇順に並べ替えて連結し、`signature-set` または `body-set` の種別でもう一度ハッシュする。定義の数が一つでも同じ手順を通る。ファイルの順序、パスにも依存しない。

**決定性の検証**

LF と CRLF のコピーが同じシンボルの集合とフィンガープリントを返すこと、入力ファイルの順序を入れ替えても結果が変わらないこと、固定したフィクスチャのフィンガープリントがコミット済みのゴールデンファイルに一致することを、テストで検証する。ゴールデンの比較は CI の三つの OS（Linux、macOS、Windows）で実行する。

## 9. ベースラインと承認モデル

Stumble は、最後に確認されたドキュメントと実装の状態をリンク単位で保存する。

```text
Reviewed state                     Current state
---------------                    -------------
section digest D1                  section digest D1
symbol signature digest C1         symbol signature digest C2
                                   -> STALE: code changed
```

| Section changed | Tracked code changed | Result |
|---|---|---|
| No | No | 未確認の変更なし |
| No | Yes | STALE: コード側変更 |
| Yes | No | STALE: ドキュメント側変更 |
| Yes | Yes | STALE: 双方変更、整合性は未確認 |

両方が同じコミットで変更されていても、整合性が確認されたとはみなさない。レビュー後、明示的な `accept` 操作によって更新する。

### 9.1 リンクの状態

| 状態 | 意味 | 対象となる検査 |
|---|---|---|
| 未記録 | 文書から発見され、解決できているが、保存されていない | なし（`UNRECORDED_REFERENCE` として提示） |
| 記録済み | 解決先が `baseline.lock` に保存されている | 参照整合性 |
| 未承認 | `links.toml` に変更追跡の対象として定義されたが、承認時の状態がない | 参照整合性（`UNREVIEWED_LINK` として提示） |
| 承認済み | 承認時のダイジェストが保存されている | 参照整合性と変更追跡 |

初回導入時、インデックスの作成や参照の記録だけで全仕様を確認済みとはみなさない。

### 9.2 保存する内容

ファイル全体でフィンガープリントスキーマのバージョンを記録し、承認済みのリンクごとに、リンク ID、セクションのダイジェスト、監視する各フィンガープリントのダイジェスト、および状態ダイジェストを記録する。セクション ID、ターゲット ID、監視対象はリンク ID を介して `links.toml` から得る。

- 個別のダイジェストは、どちら側が変化したかを区別するために用いる。
- 状態ダイジェストは、リンクの定義（セクション ID、ターゲット ID、監視対象）と個別のダイジェストから計算する。承認後に `links.toml` のリンク定義を書き換えた場合、保存済みの状態は別の定義に対するものになるため、未承認（`UNREVIEWED_LINK`）として扱う。
- 状態ダイジェストは、マージ時の取りこぼしも防ぐ。二つのブランチが同じリンクのセクション側とコード側を別々に承認した場合、個別の行だけでは Git が自動的にマージし、誰も確認していない組み合わせが成立しうる。どちらの承認も状態ダイジェストの行を書き換えるため、必ず衝突する。
- 衝突したリンクは、マージ後の状態で再確認して承認し直す。

ファイル形式は TOML の配列テーブルとし、リンク ID の順に並べ、キーの順序を固定する。無関係なリンクの更新が衝突しにくくなる。

Git コミットは任意の追跡情報であり、未コミット変更がある場合の完全なスナップショットとは限らない。判定には用いない。

### 9.3 承認の規則

- `check` は `baseline.lock` を変更しない。
- `accept` は対象のリンクまたはセクションを明示する。すべてのリンクを無条件に承認する操作は提供しない。
- 参照切れや不完全な解析を、正常な状態として承認しない。
- コード側だけが変化し、セクションが承認時から変わっていないリンクを承認する場合は、文書が引き続き正確であることを確認した旨のフラグ（`--doc-still-accurate`）を要求する。フラグがなければ、セクションの本文と現在のコードを提示して拒否する。
- セクション側だけが変化したリンクは、セクション単位でまとめて報告し、まとめて承認できる。
- CI ではベースラインの変更もコードレビューの対象にする。ロックファイル単体で不正な承認や改ざんを防げるわけではない。

## 10. 診断モデル

| Diagnostic | Meaning | Default severity | Phase |
|---|---|---|---|
| `BROKEN_REFERENCE` | 信頼できる参照の解決先がない。明示リンクのセクションが存在しない、または一意に定まらない場合を含む | Error | 1 |
| `UNRESOLVED_REFERENCE` | 修飾名・呼び出し形式・ファイル名形式の推定参照が一度も解決できていない（単独の識別子は件数だけを数え、診断にしない。§7） | Notice | 1 |
| `AMBIGUOUS_REFERENCE` | 修飾名・呼び出し形式・ファイル名形式の推定参照の解決先を一意に定められない（単独の識別子は件数だけを数え、診断にしない。§7） | Notice | 1 |
| `UNRECORDED_REFERENCE` | 解決できた推定参照が記録されていない | Notice | 1 |
| `STALE_CODE` | 承認時から監視対象コードが変化 | Warning | 1 |
| `STALE_DOCUMENT` | 承認時から関連セクションが変化 | Warning | 1 |
| `STALE_BOTH` | 両者が変化し、再確認が必要 | Warning | 1 |
| `UNREVIEWED_LINK` | 変更追跡の対象だが、現在のリンク定義に対する承認時の状態がない | Notice | 1 |
| `ANALYSIS_INCOMPLETE` | 未対応能力、解析失敗、互換性の問題 | Warning | 1 |
| `ORPHANED_SECTION` | 以前の追跡対象がすべて失われた | Warning | 2 |

`required = true` と設定したアナライザーが失敗した場合は、重大度の設定にかかわらず検査を完了できない状態（終了コード `2`）とする。

`ANALYSIS_INCOMPLETE`（作業項目 3）は、アナライザーごとに一つの診断にまとめ、影響を受けたパスを最大 10 件、詳細の行に列挙する。次の場合に出す。いずれも `BROKEN_REFERENCE` にはならず、成功とも見なさない。

- `config.toml` に書かれたアナライザーが、このビルドに存在しない（`Analyzer "ada" is not available in this build.`）。
- アナライザーが `partial` または `failed` を返した（§6.6）。構文エラーのファイル、モジュールに属さない Go ファイルなど。アナライザーの出力が §6.6 の検証に通らない場合も `failed` として扱う。
- `mode = "precise"` が指定された（Phase 1 では常に syntactic で解析する。§6.3）。

`required = true` の扱いは `failed` の場合だけである。`partial` と、存在しないアナライザー（`required` の値にかかわらず）は `ANALYSIS_INCOMPLETE` のままで、終了コードは `[policy] fail_on` と重大度の設定だけで決まる。

診断には rule ID、severity、文書の位置、関連するコードの位置、変更されたフィンガープリント、検出根拠を含める。同じ原因から派生した診断は集約する。

リンクのない文書を直ちに孤立・不要と判定しない。導入手順、運用ガイド、設計判断の履歴など、コードとの直接的な関係を必要としない文書も存在する。`ORPHANED_SECTION` は以前の関係を失った場合のレビュー候補であり、自動削除の根拠ではない。

### 10.1 抑制

意図的に存在しないものを指す記述がある。チュートリアル内の架空のパスや、ビルド時に生成されるファイルなどである。これらを個別に抑制できるようにする。

```markdown
<!-- stumble-ignore -->
Create `src/plugins/my_plugin.py` with the following contents.
```

- `<!-- stumble-ignore -->` は直後のブロックの参照を抑制する。`<!-- stumble-ignore-file -->` は文書全体を抑制する。
- 文書にマーカーを入れたくない場合は、`config.toml` の `[[ignore]]` で文書と参照テキストを指定する。
- 抑制した参照は黙って捨てず、件数を報告する。

### 10.2 文書の種類ごとの方針

変更履歴や設計判断の記録（ADR）は、削除済みのシンボルやファイルを正当に名指しする。文書のパスごとに検査を切り替えられるようにする（§11 の `[[overrides]]`）。

### 10.3 既知の指摘の棚上げ（Phase 2）

導入時点で多数の指摘があるリポジトリでは、既存の指摘を `.stumble/known-findings.toml` に記録し、新規の指摘だけを失敗条件にできるようにする。

- 記録は行番号をキーにしない。文書の上部を編集しても、既知の指摘が新規の指摘に戻らない。
- 一覧の増加を CI で失敗にできる。
- これは「既知の未解決の指摘」の一覧であり、「レビュー済みの状態」を表す `baseline.lock` とは別物である。

Phase 1 では、重大度の設定を下げることで段階的な導入に対応する。

## 11. 永続化とリポジトリ構成

```text
repository/
├── docs/
├── src/                        # or internal/, packages/, etc.
├── .stumble/
│   ├── config.toml             # project settings
│   ├── links.toml              # explicit links and watch policy
│   ├── baseline.lock           # recorded references and accepted states
│   ├── known-findings.toml     # known findings (Phase 2)
│   └── cache.db                # rebuildable index (Phase 2, gitignored)
└── .gitignore
```

| File | Git tracked | Purpose |
|---|---|---|
| `config.toml` | Yes | スキャン対象、除外、使用するアナライザー、検査ポリシー |
| `links.toml` | Yes | 変更追跡の対象とする関係と監視方針 |
| `baseline.lock` | Yes | 記録済みの参照と、レビュー済みの状態 |
| `known-findings.toml` | Yes | 導入時点の既知の指摘（Phase 2） |
| `cache.db` | No | 再構築可能な解析結果（Phase 2） |

Phase 1 は永続インデックスを持たず、実行のたびにメモリ上へ再構築する。性能上必要になった時点で、永続キャッシュ（SQLite を候補とする）を導入する。専用のグラフ DB は必要としない。グラフはノード・エッジのテーブルとして管理できる。

キャッシュはファイル内容、解析設定、アナライザーおよびスキーマのバージョンを考慮して無効化する。言語固有のパッケージ依存がある場合は依存先の変更も考慮する。キャッシュを消しても検査の意味が変わらないようにする。

### Configuration example

以下は Phase 1 の作業項目 1 で確定した設定形式である。`stumble init` はこの内容を `.stumble/config.toml` に書き出す。

```toml
# .stumble/config.toml
version = 1

[scan]
documents = ["docs/**/*.md", "README.md", "CLAUDE.md", "AGENTS.md"]
exclude = ["**/.*/**", "**/vendor/**", "**/node_modules/**", "**/generated/**", "**/testdata/**"]

[analyzers.go]
mode = "syntactic"
required = true

[checks]
broken_reference = "error"
unresolved_reference = "notice"
ambiguous_reference = "notice"
unrecorded_reference = "notice"
stale_code = "warning"
stale_document = "warning"
stale_both = "warning"
unreviewed_link = "notice"
analysis_incomplete = "warning"
# orphaned_section = "warning"   # Phase 2

[policy]
fail_on = "error"
```

作業項目 8 で次のキーを追加する（提案であり、作業項目 1 の実装では未知のキーとして拒否される）。

```toml
# 変更履歴や ADR では、インラインコード由来の参照（パス・シンボル）を抽出しない。
# Markdown リンクの検査は継続する。
[[overrides]]
documents = ["CHANGELOG.md", "docs/adr/**"]
inline_references = "off"

[[ignore]]
document = "docs/tutorial.md"
reference = "src/plugins/my_plugin.py"
```

#### 設定キー

| キー | 型 | 既定値（省略時） | 意味 |
|---|---|---|---|
| `version` | 整数 | なし（必須） | 設定のスキーマ。`1` のみ受け付ける |
| `scan.documents` | 文字列の配列 | `["docs/**/*.md", "README.md", "CLAUDE.md", "AGENTS.md"]` | 検査する文書のグロブ。空の配列は不可 |
| `scan.exclude` | 文字列の配列 | `["**/.*/**", "**/vendor/**", "**/node_modules/**", "**/generated/**", "**/testdata/**"]` | 解析も検査もしないパスのグロブ。空の配列は「除外なし」を意味する |
| `analyzers.<name>.mode` | 文字列 | `syntactic` | `syntactic` または `precise` |
| `analyzers.<name>.required` | 真偽値 | `false` | `true` のアナライザーが失敗した場合は終了コード `2`（§10） |
| `checks.<rule>` | 文字列 | §10 の既定の重大度 | 診断ごとの重大度。`error`、`warning`、`notice`、`off`。`off` の診断は出力しない |
| `policy.fail_on` | 文字列 | `error` | この重大度以上の診断が一つでもあれば終了コード `1`。`error`、`warning`、`notice` |

- 既定の `exclude` に `**/.*/**`（隠しディレクトリ）と `**/testdata/**` を含めるのは、隠しディレクトリの中にはツールが作るワークツリーのコピーがあり、`testdata` にはテスト用の固定入力があり、どちらも文書の検査対象ではないのに参照切れを大量に報告するためである。
- 未知のキー、型の誤り、不正な値、TOML の構文エラーは、すべて終了コード `2` とし、標準エラーに `.stumble/config.toml` を名指しするメッセージを出す。
- `checks.<rule>` のキーは診断の rule ID を小文字にしたもの（`broken_reference` など）である。

#### グロブの意味

`scan.documents` と `scan.exclude` のパターンは、すべての OS で同じ意味を持つ。

- パターンはリポジトリルートからの相対パスで、区切りは `/` である。先頭の `/` は書けない（書くと設定エラー）。`README.md` はルート直下の `README.md` だけに一致し、サブディレクトリの同名ファイルには一致しない。
- 大文字小文字を区別する。ファイルシステムが区別しない OS（macOS、Windows）でも変わらない。
- `**` だけからなるセグメントは、0 個以上のセグメントに一致する。したがって `docs/**/*.md` は `docs/a.md` にも `docs/x/y/a.md` にも一致し、`**/vendor/**` は `vendor`、`vendor/a.go`、`a/vendor/b/c.go` に一致する。末尾の `**` も 0 個のセグメントに一致するため、`vendor/**` はディレクトリ `vendor` 自体にも一致する。
- `*`、`?`、`[...]` は一つのセグメントの中だけで一致し、`/` には一致しない。`*` は `.` で始まる名前にも一致する。構文は Go の `path.Match` に従う。
- `.gitignore` は読まない。

#### スキャン範囲

- Git や `.gitignore` に依存せず、ルート全体を歩く。
- `.git` と `.stumble` は、どの階層にあっても常に対象外とする。
- 除外パターンに一致するパスは、解析も検査もしない。除外されたディレクトリは中に入らない。文書から除外されたパスを指す参照は、検査せず「skipped」として件数に計上する。
- シンボリックリンクのディレクトリは辿らない。
- リンク先の存在は、走査で得たパスの集合との完全一致（大文字小文字を区別）で判定し、`stat` では判定しない。ファイルシステムの違いで診断が変わらないようにするためである。

AI エージェント向けの指示ファイル（`CLAUDE.md`、`AGENTS.md` など）は、古い参照がエージェントの誤判断に直結するため、既定のスキャン対象に含める。

`config.toml` はアナライザーの実行ファイルを指定しない（§6.3）。

```toml
# .stumble/links.toml
[[links]]
id = "storage-hash-algorithm"
section = "docs/storage.md#content-addressable-storage/hash-algorithm"
target = "go:example.org/stumble/internal/storage:ComputeHash()."
relation = "describes"
watch = ["signature", "body"]
```

リンク ID は利用者が付ける安定した名前とし、セクション ID やターゲット ID から導出しない。見出しの改名時は、リンク定義の `section` を更新し、改めて承認する（§9.2）。

```toml
# .stumble/baseline.lock — stumble が管理する
version = 1
fingerprint_schema = 1

[[references]]
document = "docs/storage.md"
text = "PutObject()"
kind = "symbol"
target = "go:example.org/stumble/internal/storage:PutObject()."

[[references]]
document = "docs/storage.md"
text = "internal/storage/hash.go"
kind = "path"
target = "internal/storage/hash.go"

[[accepted]]
link = "storage-hash-algorithm"
state = "sha256:<state-digest>"
section_digest = "sha256:<section-digest>"
signature_digest = "sha256:<signature-digest>"
body_digest = "sha256:<body-digest>"
```

`baseline.lock` の書式は固定であり、同じ内容からは常に同じバイト列を書き出す（TOML ライブラリのエンコーダーは使わず、Stumble 自身の書き出し処理で出力する）。

- 先頭に `version = 1` と `fingerprint_schema = 1` を置く。
- `[[references]]` のキーの順序は `document`、`text`、`kind`、`target`。`kind` は `symbol`（`target` はシンボル ID）または `path`（`target` はリポジトリ内のパス）。`kind` により、解決先がパスかシンボル ID かを推測せずに判定できる。
- `[[references]]` は `document`、`text`、`target` の順に並べる。`[[references]]` のブロックを `[[accepted]]` のブロックより前に置く。
- ブロックの間と先頭部の後は空行一行とする。改行は LF、末尾は改行一つで終える。
- 文字列は TOML の基本文字列として書き、`"` と `\` と制御文字をエスケープする。非 ASCII 文字はそのまま書く。
- 読み込みでは未知のキーを拒否する（終了コード 2）。

## 12. CLI design

以下は予定するインターフェースであり、現時点で利用可能なコマンドではない。

```bash
stumble init
stumble analyzers list
stumble discover
stumble record
stumble record --update docs/storage.md
stumble check
stumble check --format json
stumble status
stumble context internal/storage/hash.go
stumble accept storage-hash-algorithm
stumble accept --section 'docs/storage.md#hash-algorithm'
stumble accept storage-hash-algorithm --doc-still-accurate

# Phase 2
stumble check --base origin/main
stumble migrate
stumble adopt
```

| Command | Purpose | Phase |
|---|---|---|
| `init` | プロジェクト設定の初期化 | 1 |
| `analyzers list` | アナライザーと能力の一覧 | 1 |
| `discover` | 文書内の参照と解決状態、関係候補の提示（書き込まない） | 1 |
| `record` | 解決できた推定参照の記録、参照テキストが消えた記録の除去。`--update` で解決先の付け替え | 1 |
| `check` | 参照整合性と変更追跡の検査（書き込まない） | 1 |
| `status` | 未記録・未承認のリンクや解析対象外の概要 | 1 |
| `context` | コードに関連する文書・診断の取得 | 1 |
| `accept` | リンクまたはセクションを指定した状態の承認 | 1 |
| `check --base` | 指定 ref からの変更に関連する診断の抽出 | 2 |
| `migrate` | フィンガープリントスキーマの機械的な移行 | 2 |
| `adopt` | 既知の指摘の記録 | 2 |

出力例：

```text
ERROR   BROKEN_REFERENCE  docs/storage.md:42
        Recorded reference `DeleteObject()` no longer resolves.
        Recorded target: go:example.org/stumble/internal/storage:DeleteObject().

WARN    STALE_CODE        storage-hash-algorithm
        docs/storage.md#content-addressable-storage/hash-algorithm
        ComputeHash: body fingerprint changed since acceptance.
        Target: internal/storage/hash.go:12

NOTICE  UNRECORDED_REFERENCE  docs/storage.md:57
        `GetObject()` resolves to internal/storage/object.go:48 but is not recorded.
```

CLI の終了コードは次のような区別を想定する。

- `0`: 設定された失敗条件なし。
- `1`: ポリシー上の検査違反。
- `2`: 設定・実行エラー、必須アナライザーの失敗など、検査を完了できない状態。

警告で CI を失敗させるかはポリシーで設定可能にする。

### 12.1 確定した規約（作業項目 1）

- **ルート**: 作業ディレクトリ自身またはその祖先のうち、`.stumble/` ディレクトリを持つ最も近いものをリポジトリルートとする。`init` 以外のコマンドは、該当がなければ終了コード `2` で `stumble: no .stumble directory found in <dir> or any parent; run stumble init` を標準エラーに出す。
- **`init`**: 作業ディレクトリに `.stumble/config.toml`（§11 の内容）だけを作成し、`Created .stumble/config.toml` と出力する。`links.toml` と `baseline.lock` は作らない。`.stumble/config.toml` がすでに存在する場合は、ファイルに触れず終了コード `2` で拒否する。
- **`check`**: `check [--format text|json]`（既定は `text`）。ファイルを書き込まない。`--format` に未知の値を渡すと終了コード `2`。
- **フラグ**: `-flag` と `--flag` のどちらも受け付け、位置引数の前後のどちらにも置ける（`accept <id> --doc-still-accurate`）。`--` 以降はすべて位置引数とする。
- **終了コード**: `1` は、`[policy] fail_on` 以上の重大度の診断が一つでもあるとき。`2` は設定・使い方・実行時のエラー。重大度が `off` の診断は出力せず、終了コードにも影響しない。
- **エラー表示**: エラーは `stumble: <message>` として標準エラーに出す。設定ファイルのエラーは `.stumble/config.toml` を名指しする。
- **`analyzers list`**（作業項目 3）: `.stumble/config.toml` を読み、このビルドに登録されたアナライザーを名前順に表示する。1 行目は `<name>  <version>  mode=<実効モード>  required=<true|false>`、続く 2 行はインデントして、`languages=<..>  extensions=<..>  fingerprint_schema=<n>` と、能力（`symbol_index=true signature_fingerprint=false ...`）を出す。precise が指定されているときは、1 行目の末尾に `(precise requested; using syntactic)` を付ける。設定にあって登録されていないアナライザーは `<name>  (not available)` と表示する。終了コードは、成功で `0`、設定エラーで `2`。
- **`discover`**（作業項目 5）: `discover` は引数を取らず、ファイルを書き込まない。抽出したインラインコードの参照を、文書、セクション ID の順にまとめ、1 参照を 1 行で出す。`<path>:<line>  <form>  <state>  ` に参照テキスト（バッククォート付き）と ` -> <解決先>` が続く（解決先は、シンボルは `<ID> <path>:<line>`、パスとファイルは `<path>`）。曖昧なものは候補を次の行にインデントして並べる。`check` が通知しない単独の識別子には末尾に `(not reported)` を付ける。同じテキストが繰り返されるときは `(also lines 12, 30)`（1 行のときは `(also line 12)`）を付ける。最後に `N references: N resolved, N ambiguous, N unresolved; N skipped (N outside repository, N URLs, N excluded)` を出す。`skipped` はインラインコードのうち検査しなかったものの数である。終了コードは、成功で `0`、設定・実行エラーで `2`。
- **人間向けの出力**: 診断ごとに 1 行目を `%-8s%-16s  %s`（ラベル、rule ID、位置）で出す。ラベルは `ERROR`、`WARN`、`NOTICE`。位置は `path:line`、リンク診断ではリンク ID。続けて詳細の行を 8 桁のインデントで出し、診断の間を空行で区切る。同じ原因の繰り返しは `Also at lines 12, 30.`（1 件のときは `Also at line 12.`）の行にまとめる。最後に空行を置き、集計行 `N errors, N warnings, N notices; N suppressed, N skipped, N unreported bare identifiers` を出す（1 件のときは単数形）。`unreported bare identifiers` は、一意に解決できず個別には通知しない単独の識別子の、文書とテキストの組の数である（§7）。診断がなければ集計の前に `No problems found.` を出す。`skipped` は、URL、リポジトリの外、除外パスの参照の合計である。

```text
ERROR   BROKEN_REFERENCE  docs/guide.md:3
        Link target `missing.md` does not exist.

1 error, 0 warnings, 0 notices; 0 suppressed, 0 skipped, 0 unreported bare identifiers
```

## 13. Git / CI / AI エージェント連携

### Git and CI

`check` は `baseline.lock` と現在の解析状態を比較する。Git がなくてもワークツリーの全体検査は可能にする。

`--base`（Phase 2）は差分検査用であり、ベースラインの代替ではない。指定 ref との merge-base からの変更を起点に、変更された文書・コードに関連する診断を抽出する。削除・改名したターゲットを見落とさないよう、過去の承認済みリンクも参照する。差分を取得できない場合は全体検査への明示的なフォールバックまたはエラーとする。

CI ではアナライザーのバージョンを固定する。§8.2 の要件を満たすことで、開発者の環境で書いたベースラインを CI でそのまま比較できるようにする。

```yaml
# Illustrative GitLab CI job; assumes a pinned Stumble binary is installed.
documentation-drift:
  stage: test
  script:
    - stumble check --format json > stumble-report.json
  artifacts:
    when: always
    paths:
      - stumble-report.json
```

JSON は安定したスキーマを用意し、将来的に SARIF 出力を追加する。Stumble 自身は CI プラットフォームに依存しない。

### 13.1 JSON 出力のスキーマ（schema_version 1）

`stumble check --format json` は、2 スペースでインデントした一つの JSON オブジェクトと末尾の改行を標準出力に書く。キーは snake_case とし、空の任意項目は出力しない。

```json
{
  "schema_version": 1,
  "tool": {
    "name": "stumble",
    "version": "0.1.0-dev"
  },
  "summary": {
    "errors": 1,
    "warnings": 0,
    "notices": 0,
    "suppressed": 0,
    "skipped": {
      "outside_repository": 0,
      "url": 2,
      "excluded": 0
    },
    "unreported_bare_identifiers": {
      "ambiguous": 0,
      "unresolved": 0
    }
  },
  "analyzers": [],
  "diagnostics": [
    {
      "rule": "BROKEN_REFERENCE",
      "severity": "error",
      "message": "Link target `missing.md` does not exist.",
      "document": {
        "path": "docs/guide.md",
        "line": 3
      },
      "occurrences": [
        9
      ]
    }
  ]
}
```

- `summary.unreported_bare_identifiers` は、個別には通知しない単独の識別子（§7）の件数で、曖昧なもの（`ambiguous`）と未解決のもの（`unresolved`）の、文書とテキストの組の数である。常に出力し、0 もありうる。このキーは作業項目 5 で加えたもので、`schema_version` は変えない。
- `analyzers` は `{name, mode, status}` の配列（アナライザー名の昇順）、`diagnostics` は診断の配列で、どちらも空のときは `[]` とする。`mode` は実際に解析したモード、`status` は `complete`、`partial`、`failed`、または設定にあって登録されていない場合の `unavailable`。
- 診断のキーは `rule`、`severity`（`error`、`warning`、`notice`）、`message`、`document`（`path`、`line`、`section`）、`analyzer`（文書の位置を持たない `ANALYSIS_INCOMPLETE` の対象アナライザー名）、`occurrences`、`link`、`reference`（`text`、`form`、`provenance`、`recorded`）、`target`（`id`、`path`、`line`）、`recorded_target`、`changed`、`candidates`、`links`。`rule`、`severity`、`message` 以外は、値があるときだけ出力する。
- `occurrences` は、同じ原因の繰り返しのうち `document.line` 以外の行を昇順に並べる。同じ文書内の同じリンク先の繰り返しは一つの診断に集約する。
- 診断は、文書パス、行、rule、リンク、参照テキストの順に整列する。同じ入力から常に同じ出力が得られる。
- 互換性の規則: 項目の追加は `schema_version` を変えない。既存の項目の削除、型や意味の変更は `schema_version` を上げる。利用者は未知のキーを無視する。

### 導入の手順

1. `init` で設定を作成し、`check` で現状を把握する。初期は `broken_reference` 以外を失敗条件にしない。指摘が多い場合は重大度を下げる。
2. 誤検知を抑制（§10.1）と文書の種類ごとの方針（§10.2）で整理する。
3. `record` で推定参照を記録し、以後の参照切れを検出できるようにする。
4. 重要なセクションから `links.toml` に `describes` を定義し、レビューのうえ `accept` する。
5. 警告量を把握してから、段階的に厳格化する。

### AI coding agents

エージェントは実装前に `context` で対象のコードに関連する文書を取得し、実装後に `check` を実行する。診断から、更新対象となるセクションや関連コードを特定できる。

エージェントによる機械的な承認でレビューを省略する運用は避ける。`accept` が文書の更新または明示的な確認フラグを要求する（§9.3）のはこのためである。Stumble の CLI は LLM の利用有無に関係なく、同じ診断を提供する。

## 14. 実装技術の候補

| Component | Initial candidate |
|---|---|
| Core CLI | Go。Phase 1 で Go アナライザーをプロセス内に組み込むため |
| Markdown parser | CommonMark / GFM 互換の AST パーサー |
| Go analyzer | `go/parser`、`go/ast`（syntactic）。`go/packages`（precise、Phase 2） |
| External analyzers | 独立した実行ファイル、言語は自由（Phase 2） |
| Analyzer protocol | Versioned JSON Lines over stdin/stdout（Phase 2） |
| Optional generic analyzers | Tree-sitter |
| Index storage | メモリ上の再構築型（Phase 1）。SQLite（Phase 2、必要な場合） |
| Fingerprints | SHA-256 + versioned normalization |
| Change scope | Git（Phase 2、任意） |
| Diagnostics | Human-readable text / JSON; SARIF later |

MVP では、外部プロセスのプロトコル、永続キャッシュ、複雑なグラフ DB、常駐サービスなどの運用コストを避ける。

実装の前提として次を決めた。

- Go のモジュールパスは `github.com/shutx-net/stumble` とする。
- Go は 1.27 を用いる。`go.mod` の `go` ディレクティブが基準であり、開発環境は Nix flake（`flake.nix`）、CI は `actions/setup-go` で `go.mod` のバージョンを使う。
- Markdown パーサーは goldmark v1.8.7（CommonMark と GFM の表・取り消し線）、TOML の読み込みは BurntSushi/toml v1.6.0、スラッグの Unicode 正規化は golang.org/x/text を用いる。`baseline.lock` は決定的な出力のため、Stumble 自身の書き出し処理で生成する。
- CLI は標準の `flag` パッケージと小さなサブコマンドの振り分けで作り、CLI フレームワークは使わない。
- ライセンスは Apache-2.0 とする（`LICENSE`）。

## 15. MVP and roadmap

### Phase 0 — 事前検証

実装の前提を、小さな試作で確かめる。

- Go の構文解析による signature / body フィンガープリントを試作する。
- 実リポジトリの Git 履歴を再生し、シンボルごとに signature と body が変化する頻度を測定する。再確認の要求がどの程度の量になるかを見積もり、§8.1 の既定値を確定する。
- 実リポジトリの文書から参照を抽出し、明示参照・推定参照の件数と、解決できる割合を測定する。

実施済み。結果は [phase0-results.md](phase0-results.md)。whiteroom の文書 32 ファイルでは、明示参照が 36 件に対し、推定参照になりうるコードスパンが 17239 件あった。形式ごとの解決率は、パス形式 99.4%、ファイル名形式 67.0%、修飾名 61.5%、呼び出し形式 37.9%、大文字・数字・`_` を含む単独識別子 19.3%、小文字の単語 20.0%、小文字のドット区切り 2.7% である。§7 のとおりに識別子らしいスパンすべてを対象とすると、記録前の通知は 16730 件（組で 5921）になる。小文字の単語とドット区切りを除くと 7924 件、さらに一意に解決できない単独識別子を通知しないと 2514 件（記録後は 473 件）になる。これらは測定結果と提案であり、抽出規則と自動記録の範囲は利用者の確認後に確定する。

### Phase 1 — Deterministic core (MVP)

実装の順序と完了条件は [`phase1.md`](phase1.md) に定める。

- CLI とプロジェクト設定。
- Markdown のセクション解析、明示参照と推定参照の抽出。
- プロセス内のアナライザー境界、組み込みの Go アナライザー（syntactic）、契約検証用のテスト用アナライザー。
- シンボル・パスのインデックス（メモリ上の再構築型）、参照解決。
- 推定参照の記録（`record`）。
- シグネチャ・本体・セクションのフィンガープリント。
- ベースラインの保存・比較、対象を指定した承認、承認時の確認フラグ。
- §10 の Phase 1 の診断、抑制、文書の種類ごとの方針。
- `context` による関連ドキュメントの逆引き。
- 人間向け出力と JSON、CI 用終了コード。
- リポジトリ全体の検査。

### Phase 2 — Accuracy and adoption

- 外部プロセス方式のアナライザーとプロトコルの固定、二つ目の言語、信頼設定（§6.3）。
- Go の precise モード。
- 増分解析と永続キャッシュ、Git 差分ベースの検査（`--base`）。
- 改名・移動の候補検出、`ORPHANED_SECTION`。
- 既知の指摘の棚上げ（`adopt`）、スキーマの移行（`migrate`）。
- アナライザー開発者向け SDK / 適合テストの充実。
- SARIF、CI での診断集約。

### Phase 3 — Advanced documentation drift

- 直接・推移的な依存関係の変更による影響範囲の推定（深度やエッジ種別を制限）。
- ドキュメント内コード例、CLI、設定値等の参照検査。
- Git 履歴を用いた、導入前から切れている推定参照の検出。
- 重複・矛盾・陳腐化の候補検出を任意の補助機能として検討。
- 必要に応じて MCP などのエージェント連携を追加。

Phase 3 でも主目的は Documentation Drift Detection とし、汎用的なリポジトリ整合性管理へ無制限にスコープを拡張しない。

## 16. MVP acceptance criteria

| ID | Scenario | Expected result |
|---|---|---|
| AC-01 | Markdown リンクの対象ファイルを削除 | `BROKEN_REFERENCE` |
| AC-02 | パスとして書かれたインラインコードの対象を削除 | `BROKEN_REFERENCE` |
| AC-03 | 記録済みの推定参照が指す関数を削除 | `BROKEN_REFERENCE` |
| AC-04 | 一度も解決できていないシンボル名形式（修飾名または呼び出し形式）のインラインコード | `UNRESOLVED_REFERENCE` に留まり、`BROKEN_REFERENCE` にならない |
| AC-05 | 区切りを含むがパスではないインラインコード（`application/json` など） | 診断なし |
| AC-06 | 解決先が消えた記録がある状態で `record` を実行 | 記録は残り、`BROKEN_REFERENCE` が継続 |
| AC-07 | 解決できるが未記録の推定参照 | `UNRECORDED_REFERENCE`。`record` 後に解消 |
| AC-08 | 抑制マーカーを付けた参照 | 診断なし。抑制件数に計上 |
| AC-09 | 変更追跡の対象で、承認時の状態がないリンク | `UNREVIEWED_LINK` |
| AC-10 | 関数名を維持したまま本体を変更 | body を監視していれば `STALE_CODE` |
| AC-11 | body のみ変更し signature のみ監視 | 当該リンクの変更警告なし |
| AC-12 | 無関係な関数・セクションの変更 | 当該リンクの変更警告なし |
| AC-13 | 子セクションだけを変更 | 親セクションのリンクに変更警告なし |
| AC-14 | 意味を持たない整形のみの変更 | 正規化が対応する範囲で変更警告なし |
| AC-15 | 文書だけを変更 | `STALE_DOCUMENT` |
| AC-16 | 文書と実装を同時に変更 | `STALE_BOTH`、暗黙の承認なし |
| AC-17 | コードだけが変化したリンクをフラグなしで承認 | 拒否。確認フラグを付ければ承認 |
| AC-18 | 承認後に再検査 | 該当する stale 診断が解消（他の診断は独立） |
| AC-19 | 同名シンボルが複数存在し、修飾名または呼び出し形式で参照している（単独の識別子は規則 C により件数だけを数える） | `AMBIGUOUS_REFERENCE`、誤った自動確定なし |
| AC-20 | リンクが指す見出しと同名の見出しを、同じ親の下に追加 | `BROKEN_REFERENCE`。既存の承認状態を別のセクションへ引き継がない |
| AC-21 | 未対応言語・アナライザー障害 | `ANALYSIS_INCOMPLETE`、参照切れや成功と混同しない |
| AC-22 | 異なる OS・改行コードで同じソースを解析 | 同じフィンガープリントと診断 |
| AC-23 | ビルド制約ごとに実装を持つ関数 | 一つのシンボルとして扱い、環境によらず同じ結果 |
| AC-24 | 二つのブランチが同じリンクを別々に承認 | マージ時に `baseline.lock` が衝突 |
| AC-25 | syntactic モードでの解析 | `go` コマンドを起動せず、ネットワークアクセスなし |
| AC-26 | テスト用アナライザーを追加 | コアの検査エンジンを変更せず共通モデルに統合可能 |

本表は検査の振る舞いを定める。コマンドや設定など、本表にない Phase 1 の完了確認は [`phase1.md`](phase1.md) に定める。

WhiteRoom のような実際のリポジトリで試験運用し、誤検知、見逃し、手動承認の負担、解析時間を評価する。AST の変更検出と実際の仕様乖離は別指標として測定する。あわせて、§3.3 に挙げた設計上の特徴が運用上の価値を持つかを評価する。

## 17. Open design questions

- シンボル ID の改名・移動時の扱い。文法は SCIP の記述子に基づく形に確定した（§5.2）。曖昧さ解消子（オーバーロード）の使い方は Phase 2 で、二つ目の言語とともに決める。SCIP のシンボル文字列との変換は必要になった時点で検討する。
- セクション ID の安定性と、明示的な永続 ID の記法。スラッグとアンカーの規則は GitHub 方式に確定した（§5.1、§7.4）。GitHub 以外のレンダラーのアンカー方言への対応（解決規則の選択）は Phase 2 の選択肢とする。
- 構文だけから計算する signature は、型エイリアスの先の型の変更を検知しない。型を解決した signature（precise モード、Phase 2）が必要になるか。Go の正規化規則と、関数以外のシンボルの signature と body の区分は確定した（§8.4）。
- Go の syntactic モードで解析しない対象（`_test.go`）を、将来どこまで広げるか。範囲そのものは確定した（§6.7）。
- ベースラインがマージで衝突したときの解消手順。
- 外部アナライザーの配布・固定方式と、名前から実行ファイルへの対応付けを置く場所。
- 生成コードの扱い。複数モジュールと vendor は確定した（§6.7）。`go.work` による複数モジュールの結合は Phase 2 以降で検討する。
- precise モードで対象とするビルド構成の指定方法。
- 解析の完全性と CI の失敗ポリシーの初期値。Phase 0 の測定結果で見直す。
- 配布形態。
- 配布名。`stumble` は crates.io と npm で取得済みである（2026-12 時点）。
- 対応言語の優先順位。

## 18. Summary

Stumble は、既存の Markdown を正本として維持したまま、ドキュメントとソースコード間の関連性を追跡する Documentation Drift Detector である。

共通の解析基盤上に、参照整合性検査と、承認済み状態からの変更検査を実装する。参照は、現在の状態で判定できる明示参照と、解決できた記録に基づいて判定する推定参照に分ける。変更追跡はセクションとシンボルの単位で行い、監視するフィンガープリントをリンクごとに選ぶ。

言語固有の解析はコアから独立した境界の背後に置き、既定では構文解析だけを用いてビルドやネットワークアクセスを避ける。外部プロセスによる拡張は、二つ目の実装で契約を確かめてから固定する。

変更を乖離の確定と混同せず、根拠を伴ったレビュー要求として提示することを設計上の中核とする。

---

### References

- [fiberplane/drift](https://github.com/fiberplane/drift) — 変更追跡型の Documentation Drift Detection。MIT。
- [repowise-dev/repowise](https://github.com/repowise-dev/repowise) — コードベース索引と、文書の参照整合性検査。AGPL-3.0。
- [Detecting Outdated Code Element References in Software Repository Documentation](https://arxiv.org/abs/2212.01479)（Tan, Wagner, Treude）— 古いコード要素参照の実態調査。
- [Wait, wasn't that code here before? Detecting Outdated Software Documentation](https://arxiv.org/abs/2307.04291) — 同手法のツール化。変更履歴内の言及などによる誤検知を報告している。
- [SCIP Code Intelligence Protocol](https://github.com/scip-code/scip) — シンボル ID の文法の参考。
- [go/packages](https://pkg.go.dev/golang.org/x/tools/go/packages)、[Go Modules Reference](https://go.dev/ref/mod)、[Go Toolchains](https://go.dev/doc/toolchain) — Go の型解析とダウンロードの挙動。

Stumble は完全に独立した OSS であり、drift や repowise などの既存プロジェクトからは設計思想を参考にするに留める。フォーク、コードの移植・流用、統合は行わない。先行事例に関する記述は 2026-12 時点の各プロジェクトの公開文書に基づき、実際の検出性能は検証していない。
