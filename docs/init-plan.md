# Stumble — Initial Design

> Documentation Drift Detector for software repositories

- Status: Draft / 初期構想
- Scope: Documentation Drift Detection
- Project name: Stumble

## 1. 背景

ソフトウェアの規模が拡大すると、`docs/` に蓄積された設計書・仕様書と実装の整合性を維持することが難しくなる。特に AI コーディングエージェントを用いた継続的な開発では、コードの変更速度に対してドキュメントの更新が追いつかないことがある。

主な問題は次のとおり。

- 実装変更に伴う関連ドキュメントの更新漏れ。
- 削除・改名されたファイル、関数、型、モジュールへの参照の残存。
- 実装から切り離された旧仕様や、陳腐化した説明の蓄積。
- ファイル単位の変更検査による過剰な警告。
- 複数言語を含むリポジトリでの解析方式の不統一。
- AI エージェントが古い仕様を参照し、誤った実装判断を行うこと。

Stumble は、既存の Markdown ドキュメントとソースコードの関連性を追跡し、両者の乖離や、整合性を再確認すべき箇所を検出する OSS を目指す。

## 2. 目的とスコープ

### 2.1 Goals

- 既存の Markdown を維持し、専用 DSL への移行を要求しない。
- ドキュメントのセクションとコードのシンボルを関連付ける。
- 現在の参照整合性と、承認済み状態からの変更を独立して検査する。
- LLM を必要としない決定論的なコアを提供する。
- 言語別アナライザーをプラグイン方式で追加・交換できるようにする。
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

## 3. 基本思想

Stumble は、相補的な二つの検査方式を共通の解析基盤上に実装する。

| 検査方式 | 比較対象 | 検出するもの |
|---|---|---|
| Reference Integrity | 現在のドキュメントと現在のコード | 参照切れ、解決不能なシンボル、リンク切れ |
| Structural Drift | 承認済みの状態と現在の状態 | 関連コードの構造・シグネチャ・実装の変更 |

前者は Repowise 型の参照整合性検査、後者は drift 型の変更追跡を参考にした設計である。双方を独立した検査として扱い、同じインデックスと関連付けを再利用する。

変更があったことと、仕様が誤っていることは同義ではない。Stumble は確認すべき箇所を検出するが、自然言語仕様の真偽を判定するものではない。

## 4. 全体アーキテクチャ

```mermaid
flowchart TD
    DOC[Markdown documents] --> MD[Markdown parser]
    CODE[Source code] --> PM[Analyzer plugin manager]
    PM --> GO[Go analyzer]
    PM --> OTHER[Other language analyzers]
    GO --> IDX[Repository index]
    OTHER --> IDX
    MD --> IDX
    GIT[Git / worktree] --> IDX
    IDX --> LINK[Reference resolver / link discovery]
    EXPLICIT[Explicit and accepted links] --> LINK
    LINK --> GRAPH[Documentation traceability graph]
    GRAPH --> RI[Reference integrity checker]
    GRAPH --> SD[Structural drift checker]
    BASE[Reviewed baseline] --> SD
    RI --> DIAG[Diagnostics]
    SD --> DIAG
    DIAG --> CLI[CLI / JSON / CI]
    GRAPH --> CTX[Context / impact queries]
```

各構成要素の責務は次のとおり。

| Component | Responsibility |
|---|---|
| Repository Scanner | 対象ファイル、言語、除外設定、Git 状態の取得 |
| Markdown Parser | 見出し、セクション、リンク、コードスパンなどの抽出 |
| Plugin Manager | 言語の判定、アナライザーの起動・能力確認、結果の検証 |
| Language Analyzer | 言語固有のシンボル、構造、参照、フィンガープリントの抽出 |
| Repository Index | 解析結果の正規化、検索、キャッシュ |
| Reference Resolver | ドキュメントからコードへの参照解決 |
| Traceability Graph | セクション、シンボル、関係と根拠の管理 |
| Baseline Manager | 承認済みのリンクおよび状態の記録・比較 |
| Checkers | 参照整合性・変更検査 |
| Diagnostics | 診断の正規化、出力、CI 用終了コード |

コアは個々の言語の AST 構造やコンパイラ API に直接依存しない。

## 5. 解析単位とデータモデル

### 5.1 Documentation sections

Markdown をファイルだけでなく見出しベースのセクションに分割する。見出し階層、ファイルパス、ソース範囲、本文フィンガープリントを保持する。見出しのない文書も文書全体を一つの単位として扱えるようにする。

```markdown
# Content Addressable Storage

## Hash Algorithm
SHA-256 is used for content addressing.

## Deduplication
`PutObject()` prevents duplicate objects.
```

この例では `Hash Algorithm` と `Deduplication` をそれぞれ独立した追跡対象とする。

初期のセクション ID はパス・見出し階層・重複見出しの識別情報から生成する。見出しの改名や移動で同一性を判断できない場合には、新旧の対応候補を提示し、黙って承認状態を引き継がない。必要に応じて将来的に明示的な永続 ID を導入する。

### 5.2 Code symbols

アナライザーは、言語固有の構造を共通モデルに変換する。

- Symbol ID: 言語、パッケージ・モジュール、完全修飾名、必要な識別子。
- Kind: function, method, type, constant, module, etc.
- Source location: リポジトリ相対パスとソース範囲。
- Visibility / signature: アナライザーが取得可能な場合。
- Fingerprints: 対応する種類とアルゴリズムのバージョン。
- References / dependencies: 解決先、関係の種類、解決状態。

行番号や関数本体のハッシュをシンボル ID に使用しない。通常のコード変更で追跡対象が別物にならないようにする。改名・移動・オーバーロード等で ID の継続性を確定できない場合は再確認を要求する。

### 5.3 Traceability graph

グラフは Markdown セクションからコードシンボル・ファイルへの関係を中心とする。

```mermaid
flowchart LR
    D1[docs/storage.md#hash-algorithm] -->|describes| S1[ComputeHash]
    D2[docs/storage.md#deduplication] -->|references| S2[PutObject]
    S2 -->|calls| S1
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
| describes | 特定の実装を説明する承認済みの関係 |
| calls / depends_on | アナライザーが解決したコード間の関係（任意能力） |

リンクには出所、根拠となるテキスト範囲、解決状態、監視するフィンガープリントの種類、承認状態を持たせる。

`references` が存在するだけでは、当該セクションがシンボルの振る舞い全体を説明するとは限らない。参照の存在と変更追跡対象としての関連性を区別する。

## 6. 言語別アナライザーのプラグイン設計

### 6.1 Principles

言語別アナライザーは Stumble の中核から独立させる。言語追加のためにコアの検査エンジンを変更する必要がない設計を目指す。

- Tree-sitter ベースの汎用解析と、言語固有のコンパイラ・型解析をどちらも採用できる。
- AST ノードや言語固有の内部表現を外部契約に露出させない。
- アナライザーごとの対応能力を宣言し、未対応の解析を正常扱いしない。
- プラグイン API をバージョン管理する。
- サードパーティー製アナライザーを異なる実装言語で開発可能にする。

### 6.2 Plugin runtime

初期案では、外部実行ファイルを子プロセスとして起動する方式を採用する。通信には標準入出力上のバージョン付き JSON Lines プロトコルを用いる。以下は設計提案であり、詳細なプロトコル仕様は実装前に確定する。

```mermaid
flowchart LR
    CORE[Stumble core] <-->|Versioned JSON Lines| P1[stumble-analyzer-go]
    CORE <-->|Versioned JSON Lines| P2[stumble-analyzer-ada]
    CORE <-->|Versioned JSON Lines| P3[Third-party analyzer]
```

共有ライブラリ方式と比較し、言語・ABI への依存を抑えやすく、プラグイン単位の障害処理やタイムアウト管理が可能である。反面、起動コストや IPC のオーバーヘッドが発生するため、ファイル単位で毎回起動せず、一回の解析セッションでバッチ処理する。

サブプロセスはセキュリティ上のサンドボックスではない。プラグインは任意コードを実行できるため、信頼済みの実行ファイルのみを明示的な設定で有効化する。リポジトリ由来の設定から未知のプラグインを自動実行しない。CI ではバージョン・実行環境の固定と権限の最小化を行う。

### 6.3 Capability negotiation

```json
{
  "protocol_version": 1,
  "analyzer": "go",
  "analyzer_version": "0.1.0",
  "languages": ["go"],
  "extensions": [".go"],
  "capabilities": {
    "symbol_index": true,
    "signature_fingerprint": true,
    "body_fingerprint": true,
    "dependency_graph": true,
    "type_resolution": true
  },
  "fingerprint_schema_version": 1
}
```

コアはプラグインとの互換性を確認し、解析能力に応じて検査を有効化する。未対応・部分解析・解析失敗は、参照切れとは区別した診断として報告する。

### 6.4 Protocol operations

| Operation | Purpose |
|---|---|
| `initialize` | プロトコル・バージョン・能力の交換 |
| `analyze` | 対象ファイルまたはパッケージの解析 |
| `shutdown` | 解析セッションの終了 |

リクエスト ID、応答、構造化エラー、部分解析の状態を定義する。標準出力はプロトコル専用、標準エラー出力はログ専用とする。タイムアウト、応答サイズ、並列数をコア側で制御する。

解析要求にはリポジトリルート、対象パス、解析オプションを含める。言語によってパッケージ全体のコンテキストが必要になるため、単一ファイル解析を必須にしない。原則として解析対象のコードをビルド・実行せず、依存取得や外部ネットワークアクセスを暗黙に行わない設計とする。

### 6.5 Normalized analyzer output

以下はアナライザー応答の概念例である（実際のワイヤー形式は未確定）。

```json
{
  "status": "complete",
  "symbols": [
    {
      "id": "go:example.org/stumble/internal/storage:ComputeHash",
      "name": "ComputeHash",
      "kind": "function",
      "path": "internal/storage/hash.go",
      "range": {"start_line": 12, "end_line": 14},
      "fingerprints": {
        "signature": "sha256:<signature-digest>",
        "body": "sha256:<body-digest>"
      }
    }
  ],
  "references": [],
  "diagnostics": []
}
```

コアが期待する出力形式、決定論的な結果、パス・範囲・ID の正当性、フィンガープリントの互換性を検証するプラグイン適合テストを提供する。

### 6.6 Initial language support

最初のリファレンス実装は Go を候補とする。Go 標準の `go/parser`、`go/ast`、`go/types` や、必要に応じてパッケージ解析を用いる。

将来の候補は Ada/SPARK、Rust、TypeScript/JavaScript、Python など。Tree-sitter を利用するアナライザーも追加できるが、構文解析だけでは完全な型・シンボル解決ができない場合がある。各プラグインが対応範囲を明示する。

Ada/SPARK は WhiteRoom のような複数言語のリポジトリを想定した将来的な候補であり、MVP の必須要件とはしない。

## 7. 参照解決とリンク発見

Markdown AST から候補を抽出し、Repository Index と照合する。

| Reference | Strategy |
|---|---|
| Markdown の相対リンク | ファイル・アンカー解決 |
| `internal/storage/hash.go` | パスの完全一致 |
| `storage.ComputeHash` | 名前空間・シンボル検索 |
| `ComputeHash()` | 関数候補の解決 |
| コードブロック | 対応言語の解析（将来拡張） |
| 自然言語による機能説明 | 明示的なリンク、または関連候補の提示 |

解決結果には次の状態を持たせる。

- `resolved`: 一意かつ根拠のある参照解決。
- `ambiguous`: 複数候補が存在する。
- `unresolved`: 参照と判断できるが解決先を特定できない。
- `unsupported`: 対象言語・参照種別の解析能力が不足する。

一般的なインラインコードやコード例がリポジトリ内のシンボルを指しているとは限らない。明示的な参照か、十分な文脈があるものを優先する。推定参照の不一致を無条件に CI エラーにしない。

リンクの出所は `explicit`、`discovered`、`accepted` などで区別する。明示的なリンクや一意に解決できる参照は自動的にインデックスへ反映し、変更追跡対象として承認する操作とは分ける。曖昧な候補は利用者に提示する。

Markdown に独自記法を必須にせず、外部のリンク定義ファイルでも関係を指定できるようにする。

## 8. フィンガープリントと変更追跡

コードのテキスト全体のハッシュだけでなく、言語アナライザーが生成した正規化済みの構造を種類別にハッシュ化する。

| Fingerprint | Meaning |
|---|---|
| signature | 引数、戻り値、型、言語固有の宣言構造 |
| body | 関数本体・実装構造 |
| dependencies | 解決できた直接依存関係（任意） |
| section | Markdown セクションの正規化本文 |
| file | シンボル解析できない場合の明示的なフォールバック |

コメントや整形だけの変更を無視するかどうかは、言語ごとの意味を考慮する。ディレクティブや意味を持つコメントなどを誤って除外してはならない。正規化規則はバージョン管理する。

例えば `sha256.Sum256(data)` が別のハッシュ処理に変わった場合、シグネチャが不変でも本体フィンガープリントの変更を検知できる。ただし、変更が仕様に影響するかはレビューで判断する。

リンクごとに監視対象を選択可能にする。API の説明では `signature`、アルゴリズムの説明では `body` を監視するといった粒度の制御を提供する。

アナライザーやフィンガープリントスキーマの変更時に、異なる方式のハッシュを直接比較しない。互換性がないベースラインは再確認・再生成を要求する。

## 9. ベースラインと承認モデル

Stumble は最後に確認されたドキュメントと実装の状態をリンク単位で保存する。

```text
Reviewed state                     Current state
---------------                    -------------
section digest D1                  section digest D1
symbol body digest C1              symbol body digest C2
                                   -> STALE: code changed
```

| Section changed | Tracked code changed | Result |
|---|---|---|
| No | No | 未確認の変更なし |
| No | Yes | STALE: コード側変更 |
| Yes | No | STALE: ドキュメント側変更 |
| Yes | Yes | STALE: 双方変更、整合性は未確認 |

両方が同じコミットで変更されていても、整合性が確認されたとはみなさない。レビュー後、明示的な `accept` 操作によって更新する。

ベースラインにはリンク ID、セクション ID、ターゲット ID、監視するフィンガープリント、承認時の各ダイジェスト、解析スキーマのバージョン、任意の Git コミット情報を記録する。Git コミットは追跡情報であり、未コミット変更がある場合の完全なスナップショットとは限らない。

`check` は承認済みベースラインを変更しない。`accept` は対象を明示し、参照切れや不完全な解析を正常な状態として承認しない。CI ではベースライン変更もコードレビューの対象にする。ロックファイル単体で不正な承認や改ざんを防げるわけではない。

初回導入時は未承認のリンクを `UNREVIEWED` として区別する。インデックス作成だけで全仕様を確認済みとみなさない。

## 10. 診断モデル

| Diagnostic | Meaning | Default severity |
|---|---|---|
| `BROKEN_REFERENCE` | 信頼できる参照の解決先が消失 | Error |
| `STALE_CODE` | 承認時から監視対象コードが変化 | Warning |
| `STALE_DOCUMENT` | 承認時から関連セクションが変化 | Warning |
| `STALE_BOTH` | 両者が変化し、再確認が必要 | Warning |
| `AMBIGUOUS_REFERENCE` | 参照先を一意に解決できない | Notice |
| `UNREVIEWED_LINK` | 変更追跡のベースラインが未承認 | Notice |
| `ORPHANED_SECTION` | 以前の追跡対象がすべて失われた | Warning |
| `ANALYSIS_INCOMPLETE` | 未対応能力、解析失敗、互換性の問題 | Notice / Error by policy |

診断には rule ID、severity、文書の位置、関連するコードの位置、変更されたフィンガープリント、検出根拠を含める。同じ原因から派生した診断は必要に応じて集約する。

リンクのない文書を直ちに孤立・不要と判定しない。導入手順、運用ガイド、設計判断の履歴など、コードとの直接的な関係を必要としない文書も存在する。`ORPHANED_SECTION` は以前の関係を失った場合のレビュー候補であり、自動削除の根拠ではない。

## 11. 永続化とリポジトリ構成

```text
repository/
├── docs/
├── src/                     # or internal/, packages/, etc.
├── .stumble/
│   ├── config.toml          # project settings
│   ├── links.toml           # explicit / accepted relationships
│   ├── baseline.lock       # reviewed fingerprints
│   └── cache.db            # rebuildable index (gitignored)
└── .gitignore
```

| File | Git tracked | Purpose |
|---|---|---|
| `config.toml` | Yes | スキャン対象、除外、プラグイン、検査ポリシー |
| `links.toml` | Yes | 明示・承認済みの関係と監視方針 |
| `baseline.lock` | Yes | レビュー済み状態の記録 |
| `cache.db` | No | 再構築可能な解析結果 |

永続化には SQLite を候補とする。初期段階で専用グラフ DB を必要としない。グラフはノード・エッジのテーブルとして管理できる。

キャッシュはファイル内容、解析設定、アナライザーおよびスキーマのバージョンを考慮して無効化する。言語固有のパッケージ依存がある場合は依存先の変更も考慮する。キャッシュを消しても検査の意味が変わらないようにする。

### Configuration example

以下は提案中の設定形式であり、実装済みの仕様ではない。

```toml
version = 1

[scan]
documents = ["docs/**/*.md", "README.md"]
exclude = ["**/vendor/**", "**/node_modules/**", "**/generated/**"]

[analyzers.go]
command = "stumble-analyzer-go"
required = true

[checks]
broken_reference = "error"
stale_code = "warning"
stale_document = "warning"
stale_both = "warning"
unreviewed_link = "notice"
analysis_incomplete = "warning"
```

```toml
# .stumble/links.toml
[[links]]
section = "docs/storage.md#hash-algorithm"
target = "go:example.org/stumble/internal/storage:ComputeHash"
relation = "describes"
watch = ["signature", "body"]
```

プラグインのコマンド設定は利用者・CI の信頼ポリシーに従って解決する。

## 12. CLI design

以下は予定するインターフェースであり、現時点で利用可能なコマンドではない。

```bash
stumble init
stumble plugins list
stumble index
stumble discover
stumble check
stumble check --format json
stumble check --base origin/main
stumble status
stumble context internal/storage/hash.go
stumble accept 'docs/storage.md#hash-algorithm'
```

| Command | Purpose |
|---|---|
| `init` | プロジェクト設定の初期化 |
| `plugins list` | アナライザーと能力の一覧 |
| `index` | インデックスの構築・更新 |
| `discover` | 関係候補の検出・提示 |
| `check` | 参照整合性と変更追跡の検査（必要に応じて index 更新） |
| `status` | 未承認リンクや解析対象外の概要 |
| `context` | コードに関連する文書・診断の取得 |
| `accept` | 明示的なリンク・状態の承認 |

出力例：

```text
ERROR   BROKEN_REFERENCE  docs/storage.md:42
        Referenced symbol DeleteObject no longer exists.

WARN    STALE_CODE        docs/storage.md#hash-algorithm
        ComputeHash: body fingerprint changed since acceptance.
        Target: internal/storage/hash.go:12

NOTICE  UNREVIEWED_LINK   docs/storage.md#deduplication
        PutObject has no reviewed baseline.
```

CLI の終了コードは次のような区別を想定する。

- `0`: 設定された失敗条件なし。
- `1`: ポリシー上の検査違反。
- `2`: 設定・実行エラー、必須アナライザーの失敗など、検査を完了できない状態。

警告で CI を失敗させるかはポリシーで設定可能にする。

## 13. Git / CI / AI エージェント連携

### Git and CI

通常の `check` は承認済みベースラインと現在の解析状態を比較する。Git がなくてもワークツリーの全体検査は可能にする。

`--base` は将来的な差分検査用であり、ベースラインの代替ではない。指定 ref との merge-base からの変更を起点に、変更された文書・コードに関連する診断を抽出する。削除・改名したターゲットを見落とさないよう、過去の承認済みリンクも参照する。差分を取得できない場合は全体検査への明示的なフォールバックまたはエラーとする。

CI での初期運用は、確定的な参照切れをエラーに、変更による再確認要求を警告にする。既存の大量の警告を把握してから段階的に厳格化する。

```yaml
# Illustrative GitLab CI job; assumes Stumble and a pinned analyzer are installed.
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

### AI coding agents

エージェントは実装前に `context` で対象のコードに関連する文書を取得し、実装後に `check` を実行する。診断から、更新対象となるセクションや関連コードを特定できる。

エージェントによる機械的なベースライン更新だけでレビューを省略する運用は避ける。Stumble の CLI は LLM の利用有無に関係なく、同じ診断を提供する。

## 14. 実装技術の候補

| Component | Initial candidate |
|---|---|
| Core CLI | Go（Rust 等も選択肢、未確定） |
| Markdown parser | CommonMark 互換の AST パーサー |
| Language plugins | 独立した実行ファイル、言語は自由 |
| Plugin protocol | Versioned JSON Lines over stdin/stdout |
| Go analyzer | Go AST / type analysis |
| Optional generic analyzers | Tree-sitter |
| Index storage | SQLite |
| Fingerprints | SHA-256 + versioned normalization |
| Change scope | Git |
| Diagnostics | Human-readable text / JSON; SARIF later |

MVP では汎用性を保ちつつ、プラグイン ABI、複雑なグラフ DB、常駐サービスなどの運用コストを避ける。採用言語や依存ライブラリは実装開始時に確定する。

## 15. MVP and roadmap

### Phase 1 — Deterministic core (MVP)

- CLI とプロジェクト設定。
- Markdown のセクション解析、相対リンク・明示的参照の抽出。
- バージョン付きプラグイン契約、プラグインマネージャー、Go リファレンスアナライザー。
- シンボル・パスのインデックス、明示的リンクと確度の高い自動参照解決。
- シグネチャ・本体・セクションのフィンガープリント。
- ベースラインの保存・比較、対象を指定した承認。
- 参照切れ、STALE、未承認、解析不完全の診断。
- 人間向け出力と JSON、CI 用終了コード。
- リポジトリ全体の検査。SQLite キャッシュは性能上必要であれば導入し、初期には再構築型インデックスでもよい。

### Phase 2 — Accuracy and adoption

- 増分解析と永続キャッシュ、Git 差分ベースの検査。
- `context` による関連ドキュメント取得。
- 改名・移動の候補検出、孤立したセクションの診断。
- 言語追加、プラグイン開発者向け SDK / 適合テストの充実。
- SARIF、CI での診断集約。

### Phase 3 — Advanced documentation drift

- 直接・推移的な依存関係の変更による影響範囲の推定（深度やエッジ種別を制限）。
- ドキュメント内コード例、CLI、設定値等の参照検査。
- 重複・矛盾・陳腐化の候補検出を任意の補助機能として検討。
- 必要に応じて MCP などのエージェント連携を追加。

Phase 3 でも主目的は Documentation Drift Detection とし、汎用的なリポジトリ整合性管理へ無制限にスコープを拡張しない。

## 16. MVP acceptance criteria

| Scenario | Expected result |
|---|---|
| 参照済み関数の削除 | 信頼できる参照について BROKEN_REFERENCE |
| 関数名を維持したまま本体を変更 | body を監視していれば STALE_CODE |
| body のみ変更し signature のみ監視 | 当該リンクの変更警告なし |
| 無関係な関数・セクションの変更 | 当該リンクの変更警告なし |
| 意味を持たない整形のみの変更 | 正規化が対応する範囲で変更警告なし |
| 文書だけを変更 | STALE_DOCUMENT |
| 文書と実装を同時に変更 | STALE_BOTH、暗黙の承認なし |
| 同名シンボルが複数存在 | AMBIGUOUS_REFERENCE、誤った自動確定なし |
| 未対応言語・プラグイン障害 | ANALYSIS_INCOMPLETE、参照切れや成功と混同しない |
| 承認されていないリンク | UNREVIEWED_LINK |
| 承認後に再検査 | 該当する stale 診断が解消（他の診断は独立） |
| キャッシュなしで同じ入力を再解析 | 同じ診断結果 |
| 新しい言語プラグインを追加 | コアの検査エンジンを変更せず共通モデルに統合可能 |

WhiteRoom のような実際のリポジトリで試験運用し、誤検知、見逃し、手動承認の負担、解析時間を評価する。AST の変更検出と実際の仕様乖離は別指標として測定する。

## 17. Open design questions

- コアの実装言語と、プラグインを配布・固定する方式。
- シンボル ID と Markdown セクション ID の安定性、改名・移動時の扱い。
- 言語別の正規化規則とフィンガープリント互換性。
- 自動発見した参照のうち、変更追跡対象として承認すべき範囲。
- ベースラインの更新を分岐・マージ時に安全に扱う方法。
- モノレポ、ビルドタグ、条件付きコンパイル、生成コードの解析範囲。
- 解析の完全性と CI の失敗ポリシーの初期値。
- OSS ライセンス、配布形態、対応言語の優先順位。

## 18. Summary

Stumble は、既存の Markdown を正本として維持したまま、ドキュメントとソースコード間の関連性を追跡する Documentation Drift Detector である。

共通の解析基盤上に参照整合性検査と承認済み状態からの変更検査を実装し、言語固有の解析を独立したプラグインとして提供する。変更を乖離の確定と混同せず、根拠を伴ったレビュー要求として提示することを設計上の中核とする。

---

### Inspirations

- [fiberplane/drift](https://github.com/fiberplane/drift) — 変更追跡型の Documentation Drift Detection。
- [repowise-dev/repowise](https://github.com/repowise-dev/repowise) — コードベース解析と参照整合性検査。

本書は両プロジェクトから着想を得た独立した設計案であり、既存実装の直接的な移植・統合を前提としない。既存ツールとの機能比較や実際の検出性能は、本書では再検証していない。
