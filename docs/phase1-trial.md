# Phase 1 試験運用の結果

[`init-plan.md`](init-plan.md) §16 が求める試験運用の結果を記録する。実リポジトリ（whiteroom、caddy）の複製に Phase 1 の Stumble をかけ、誤検知、見逃し、手動承認の負担、解析時間を測った。AST の変更と実際の仕様乖離は別の指標として扱う。あわせて §3.3 の特徴を評価し、Phase 2 への設計変更案をまとめる。

数値はすべて、本書 §12 に挙げるコマンドの出力から転記した。出力は次のディレクトリにあり、リポジトリには含めない（以下、`$T` と書く）。

```text
$T = /tmp/claude-1000/-home-shutx-github-stumble/e9412c60-6009-4de8-a99a-2c3b63a931bd/scratchpad/trial
```

この文書の「評価」と「提案」は試験運用の結果に基づく判断であり、設計の確定は `init-plan.md` に反映したものに限る（§11）。

## 1. 要約

| 指標 | 結果 |
|---|---|
| 誤検知（BROKEN_REFERENCE） | whiteroom の HEAD は 0 件。履歴の再生で新たに出た 9 件のうち、本当に古い参照は 1 件、過去の記述として名指ししたもの（意図的な言及）が 8 件。caddy は 2 件とも本当に切れたアンカー |
| 誤検知（UNRESOLVED・AMBIGUOUS の通知） | whiteroom の記録後に 275 件。50 件の無作為抽出では、古い参照は 0 件、実際に曖昧なもの 8 件、参照ではないもの 42 件（84%）。参照ではないものの内訳は、Ada の名前、標準ライブラリ、システムコール、CSS、設定キーなど |
| 見逃し | 作為的な破壊 43 件（シンボルの改名 20、ファイルの削除 10、定義ファイルの削除 10、パッケージの移動 3）はすべて検出した。実際の履歴では、文書の修正で消された参照のうち、単独の識別子の古い参照 26 件（うち 9 件はテスト名、6 件は Ada・C の名前とみられる）が、記録されていなかったため `BROKEN_REFERENCE` にならなかった |
| 手動承認の負担 | 19 リンク・44 遷移（first-parent）で、`signature` 監視のコード起因の再確認は 2 件、`signature` + `body` は 6 件（3.0 倍）。ただし再確認の総数は両者とも 101 件で同じ。文書のセクションの変更が全体の 94%（95/101、`signature` + `body` の場合）を占め、コードの変更はほぼ常に文書の変更と同じ遷移で起きていた |
| 解析時間 | `check` の中央値（3 回）は whiteroom（Go 437 ファイル、文書 32 ファイル）で 0.384 秒、caddy（Go 230 ファイル、文書 5 ファイル）で 0.131 秒 |
| AST の変更と仕様乖離 | 13 件のコード起因の再確認はすべて、実際の署名または挙動の変更だった。文書側でも、シンボルを名指しする行が変わったのは 11 件。整形だけの変更で誤って発火した例はなかった |

主な設計上の発見は §10 に整理した。特に次の四点が Phase 2 の計画に効く。

1. セクションの ID は見出しに依存し、用語の統一のような一括の見出し変更で 103 リンク中 36 件が一度に切れた。
2. セクション全体のハッシュは、活発に編集される設計書では過敏である。`STALE_DOCUMENT` の大半は、対象のシンボルに触れない編集で起きていた。
3. 単独識別子を通知しない規則 C は、導入時の量を抑える一方、テスト名と、一度も記録されなかった識別子の古い参照を見逃す。
4. 呼び出し形式の引数リスト（`Backup(ctx, d, dstDir)`）は検査しておらず、シグネチャの変更で古くなった記述が HEAD に残っていた。

## 2. 対象と方法

### 2.1 対象

| 項目 | whiteroom | caddy |
|---|---|---|
| 元のリポジトリ | `/home/shutx/github/whiteroom` | `/home/shutx/github/caddy` |
| 試験運用に使った複製 | `$T/whiteroom` | `$T/caddy` |
| コーパスのコミット（HEAD） | `71b6d87f5e0e2403efc29e6ef837d74a34b1acbf`（2026-12-09） | `23ef0d17ecbf79da414e48e2918886d4d1356d34`（2026-12-02） |
| 規模 | Go 437 ファイル、シンボル 13013、文書 32 ファイル 8876 行、追跡中の全ファイル 1907 | Go 230 ファイル、シンボル 4734、文書 5 ファイル |
| 履歴 | 全 678 コミット、first-parent 93（2026-10-25 から） | 全 2895 コミット、first-parent 2839（2019-03-26 から） |

Phase 0（[phase0-results.md](phase0-results.md)）と同じコミットである。複製は元のリポジトリを `git clone --no-local` で作った。元のリポジトリは読み取りだけに使い、Stumble の書き込み系コマンド（`init`、`record`、`accept`）は複製の中でしか実行していない。試験の前後で、元のリポジトリの `git status --porcelain` はどちらも 0 行、`.stumble/` は存在しない。

履歴の再生や作為的な破壊は、さらに複製の複製（`$T/replay-*`、`$T/mut`、`$T/miss`、`$T/sens*`）の中で行い、複製の中でも元のコミットに戻せる状態を保った。

### 2.2 Stumble と実行環境

- Stumble: このリポジトリの `06560a0`（`feat: freeze the JSON schema and add the end-to-end AC suite`、作業ツリーはクリーン）から `nix develop -c go build -o $T/bin/stumble ./cmd/stumble` でビルドした。バージョン表示は `0.1.0-dev`。
- Go: 1.27.4（Nix flake の開発シェル）。
- 機械: AMD Ryzen 7 7735HS（8 コア 16 スレッド）、メモリ 30 GiB、NixOS、Linux 6.18.66。ほかの負荷が低い状態で測った。

### 2.3 設定

| リポジトリ | 設定 | 内容 |
|---|---|---|
| whiteroom | `$T/out/wr/config.default.toml` | `stumble init` が書いたまま。走査対象は `docs/**/*.md`、`README.md`、`CLAUDE.md`、`AGENTS.md`（32 文書。Phase 0 と同じ）で、除外は既定 |
| whiteroom（感度） | `$T/out/wr/config.noexclude.toml` | 除外を `.git/**` と `.stumble/**` だけにした。Phase 0 の方法（除外なし）との比較用 |
| whiteroom（感度） | `$T/out/wr/config.override-0612.toml` | 既定に `[[overrides]]` を足し、`docs/06.12-open-questions.md`（決定の記録）の `inline_references` を `off` にした |
| caddy | `$T/out/cd/config.adjusted.toml` | 走査対象に `.github/*.md` を足し、除外から `**/.*/**` を外して `.git/**` と `.stumble/**` に替えた |

caddy の既定の設定では、`CONTRIBUTING.md` と `SECURITY.md` が `.github/` にあるため走査されず（文書 2 ファイル、`BROKEN_REFERENCE` 0 件）、走査対象に足しても除外の `**/.*/**` に一致して走査されなかった。除外が文書の指定に優先するためである。除外を替えると文書は 5 ファイルになる。これは設計どおりの動作だが、導入時の摩擦である（§10 の P-12）。

whiteroom には変更履歴や ADR のような文書がない。決定の記録として最も近いのは `docs/06.12-open-questions.md` で、試験運用では既定の設定を基準にし、この文書の抽出を止めた場合の差だけを感度として測った（§3）。

## 3. 診断の件数

### 3.1 whiteroom（HEAD、既定の設定）

コマンドと出力: `stumble check`（`$T/out/wr/check-default-before-record.json`）、`stumble record`、再度 `stumble check`（`$T/out/wr/check-default-after-record.json`）。

| 規則 | 記録前（診断数） | 記録前（出現行の総数） | 記録後（診断数） | 記録後（出現行の総数） |
|---|---:|---:|---:|---:|
| `BROKEN_REFERENCE` | 0 | 0 | 0 | 0 |
| `UNRESOLVED_REFERENCE` | 235 | 331 | 235 | 331 |
| `AMBIGUOUS_REFERENCE` | 40 | 48 | 40 | 48 |
| `UNRECORDED_REFERENCE` | 1047 | 2072 | 0 | 0 |
| 合計 | 1322 | 2451 | 275 | 379 |

- 診断数は、同じ文書の同じテキストを一つにまとめた数（文書とテキストの組）。出現行の総数は、まとめた行番号（`occurrences`）を足した数。
- `record` は 1047 件を記録した（`Recorded 1047 new references, removed 0, kept 0 (0 broken).`）。`baseline.lock` は 6284 行。
- 個別には通知しない単独の識別子は 2250 組（曖昧 294、未解決 1956）。件数だけを集計行に出す。
- 検査しなかった参照は 672 件（リポジトリの外 510、URL 104、除外 58）。
- 終了コードは 0（`fail_on = "error"` で、`BROKEN_REFERENCE` が 0 件のため）。

記録前の診断を形式で分けると次のとおり（診断数。括弧内は出現行の総数）。

| 形式 | `UNRECORDED` | `UNRESOLVED` | `AMBIGUOUS` |
|---|---:|---:|---:|
| 単独の識別子 | 452（1099） | 通知しない | 通知しない |
| 修飾名 | 263（364） | 158（210） | 3（3） |
| 呼び出し形式 | 50（55） | 36（56） | 13（16） |
| ファイル名 | 123（181） | 41（65） | 24（29） |
| パス | 159（373） | 0 | 0 |

### 3.2 Phase 0 の見積もり（規則 C）との比較

Phase 0 は、規則 C（単独の識別子のうち、一意に解決できないものを通知しない）で、記録前の通知を 2514 件（組で 1207）、記録後を 473 件（組で 302）と見積もった。Phase 0 の見積もりは、パス形式を通知に含めず、除外パスを考慮せず、出現を一つずつ数えていた（と推定する）。この違いをそろえるため、除外を外した設定（感度）でも測った。

| 項目 | Phase 0 の見積もり | 実測（既定の設定） | 実測（除外なし、パス形式を除く） |
|---|---:|---:|---:|
| 記録前の通知、組 | 1207 | 1322（パス形式 159 組を含む。除くと 1163） | 1221 |
| 記録前の通知、出現数 | 2514 | 2451（パス形式 373 を含む。除くと 2078） | 2209 |
| 記録後の通知、組 | 302 | 275 | 301 |
| 記録後の通知、出現数 | 473 | 379 | 417 |
| 個別には通知しない単独の識別子（曖昧、組） | 294 | 294 | 294 |
| 同（未解決、組） | 1979 | 1956 | 1956 |

- 除外なしの設定で、記録後の組は 301 と、Phase 0 の 302 にほぼ一致した。記録前も 1221 対 1207 で、差は 1.2%。見積もりは実装によく合っている。
- 既定の設定との差（記録後で 275 対 301）は、除外（`testdata/` など）が 58 件の参照を検査対象から外したことによる。
- 出現数の差（記録後で 379 または 417 対 473）は、Phase 0 が同じ行に複数あるスパンを一つずつ数えたのに対し、Stumble が行番号の重複を除くためと推定する。個別には確かめていない。
- 単独の識別子（未解決）の組が 1979 から 1956 に減ったのは、1 文字の識別子の除外と `...` を含むスパンの扱いなど、Phase 0 の提案を実装に反映したためと推定する（個別には確かめていない）。

### 3.3 感度: 決定の記録の文書の抽出を止める

`docs/06.12-open-questions.md` に `inline_references = "off"` を指定すると、記録後の通知は 275 件から 235 件に減った（`$T/sens2`。1 文書で 15%）。ただし、この文書の参照は検査から外れる。本当に古い参照もここでは見えなくなるため、試験運用の基準にはしなかった。

### 3.4 caddy（HEAD）

調整した設定（§2.3）での結果。出力は `$T/out/cd/check-adjusted-before-record.json` と `check-adjusted-after-record.json`。

| 規則 | 記録前 | 記録後 |
|---|---:|---:|
| `BROKEN_REFERENCE` | 2 | 2 |
| `UNRESOLVED_REFERENCE` | 3 | 3 |
| `AMBIGUOUS_REFERENCE` | 4 | 4 |
| `UNRECORDED_REFERENCE` | 14 | 0 |
| 合計（診断数） | 23 | 9 |

- 個別には通知しない単独の識別子は 7 組（曖昧 1、未解決 6）。`record` は 15 件を記録した。検査しなかった参照は URL の 70 件。
- 終了コードは 1（`BROKEN_REFERENCE` が 2 件）。
- Phase 0 は規則 C の記録前の通知を 16 件と見積もった。実測の 21 は、パス形式・ファイル名形式の未記録の通知を含む。

## 4. 誤検知

### 4.1 `BROKEN_REFERENCE`

| コーパス | 件数 | 本当に古い | 意図的な言及 |
|---|---:|---:|---:|
| whiteroom HEAD | 0 | 0 | 0 |
| caddy HEAD | 2 | 2 | 0 |
| whiteroom の履歴の再生（§6、新たに出たもの） | 9 | 1 | 8 |

caddy の 2 件は `.github/CONTRIBUTING.md` の `[Values](#values)` と `[Coordinated Disclosure](#coordinated-disclosure)` である。見出しはそれぞれ `Values (WIP)`（スラッグは `values-wip`）と `Security Policy` で、GitHub でもアンカーは存在せず、どちらも本当に切れている。

whiteroom の履歴の再生（2026-11-14 から HEAD までの 44 遷移、各遷移で `record` を実行）で、記録済みの参照が切れて新たに出た 9 件（`$T/out/replay/run-manual-sig/result.json` の `refevents`）を、その行の前後を読んで分類した。

| 出現 | 参照 | 分類 | 理由 |
|---|---|---|---|
| 遷移 50 | `internal/db`（パス） | 意図的な言及 | 「SQLite（`internal/db` と …）から自作へ移行する」。移行元を名指しする記述 |
| 遷移 60 | `openLogReader` | 本当に古い | 計測のシナリオの列挙に残った、別のプロセスの読み手の関数名。関数は消えた。最後の遷移（`71b6d87`、構想書の古い記述の整理）で文書から消えた |
| 遷移 68 | `useOwn` | 意図的な言及 | 「#138 の時点では、`pulser` は `useOwn` までは…」と、過去の挙動を説明する。HEAD にも残る |
| 遷移 84 | `emptyTail`、`toEnd`、`toHead` | 意図的な言及（3 件） | 「読み手を外したので、…（`toEnd`・`toHead`・`emptyTail`）も、無い」。無いことを説明する |
| 遷移 89 | `Adopt`（3 文書） | 意図的な言及（3 件） | 「`Adopt` を、圧縮の文脈を受け取る `Adopt_Compacted` にし」「前の `Adopt` は、消した」。置き換えの経緯 |

意図的な言及の 8 件は、設計書が「消えたものを消えたと書く」ために出る。これらは消えない限り `BROKEN_REFERENCE` のまま残り、`[[ignore]]` で一件ずつ抑制するしかない。再生の最終状態（HEAD）にも、`useOwn` と `Adopt`（3 文書）の 4 件が残っている。Phase 2 の提案 P-2 で扱う。

### 4.2 `UNRESOLVED_REFERENCE` と `AMBIGUOUS_REFERENCE`（whiteroom、記録後の 275 件）

記録後の 275 診断から、`random.seed(20261213)` で 50 件を無作為に抽出し（`$T/scripts/sample.py`、抽出結果は `$T/out/wr/fp-sample.json`、分類は `$T/out/wr/fp-sample-classified.json`）、前後の文を読んで分類した。

- 「参照ではない」は、そのテキストがこのリポジトリの Go のシンボルやファイルを指す意図で書かれていないもの（誤検知）。
- 「実際に曖昧」は、文書が実際に複数の候補のどれかを指しており、通知が事実を述べているもの。誤りではないが、書いた人が直すことは少ない。
- 「古い参照」は、シンボルやファイルが消えたのに文書が残っているもの。

| 分類 | 件数 | 備考 |
|---|---:|---|
| 参照ではない | 42（84%） | 下記の内訳 |
| 実際に曖昧 | 8（16%） | 同名のメソッドや、複数のパッケージにある同名のファイル。パスやレシーバーで修飾すれば解消できる |
| 古い参照 | 0 | |

「参照ではない」42 件の内訳:

| 理由 | 件数 | 例 |
|---|---:|---|
| Ada パッケージ内の名前（Ada のアナライザーがない） | 9 | `Core.Write_Order`、`Core.Crc.Update` |
| Go 標準ライブラリのシンボル | 7 | `net.Pipe`、`time.LoadLocation`、`fs.ErrNotExist` |
| C・システムコールの名前（`name(2)` は man のセクション表記） | 7 | `flock(2)`、`access(2)`、`getauxval(AT_HWCAP)`。`stat(2)` は同名の Go 関数 `stat()` と曖昧になっていた |
| 実行時に生成されるファイル、例示のファイル名、サイトの URL パス | 7 | `writer.lock`、`results.md`、`404.html`、`password.txt` |
| 設定・JSON・WordPress のキー | 5 | `seo.titleFormat`、`site.timeZone` |
| CSS の関数 | 4 | `calc()`、`var()`、`hwb()` |
| 監査イベントの種別名 | 2 | `account.createFirst`、`store.acceptLoss` |
| 変数のフィールド（名前は実在するが、リゾルバーが変数を辿らない） | 1 | `goImpl.readCheckpoint` |

古い参照が 0 件だったのは、この種類の通知（記録されたことがなく、解決できない）が、そもそも「過去に存在した」ことを知らないためである。古さを検出するのは記録（§5）の役割であり、通知としての `UNRESOLVED_REFERENCE` は、書いた人が参照のつもりで書いたものを確認するための情報に近い。84% が参照ではないため、既定の重大度 `notice` は適切で、`warning` 以上にしてはならない。

caddy の記録後の 7 診断（`UNRESOLVED` 3、`AMBIGUOUS` 4）も分類した。古い参照は 0 件、実際に曖昧が 4 件（`Cleanup()`、`Provision()`、`Validate()`、`UnmarshalCaddyfile(...)`。インターフェースのメソッドを一般的に指している）、参照ではないものが 3 件（`fmt.Println()` 標準ライブラリ、`New()` は `ModuleInfo` の関数値でシンボルではない、`http.handlers.file_server` はモジュール ID の文字列）。

### 4.3 記録される参照の質（解決の誤り）

記録される参照が別のものを指していると、後で誤った `BROKEN_REFERENCE` になる。記録前の `UNRECORDED_REFERENCE` のうち、単独の識別子（452 組）から 25 組を無作為に抽出し（`$T/out/wr/bare-resolved-sample.json`）、解決先が文書の意図と合うかを見た。24 件は合っていた。1 件（`Op`（`By`・`ID`・`Check`・`EditHTML`）の `By`）は、構造体のフィールドを指すのに、関数 `account.By()` に解決されていた。サンプルの 4% で、小さい。

## 5. 見逃し

### 5.1 作為的な破壊（whiteroom、記録済みの状態から）

`$T/mut`（記録済みの HEAD の複製）に対し、1 件ずつ破壊し、`stumble check` が対応する `BROKEN_REFERENCE` を出すかを確かめた（`$T/scripts/mutate.py`、結果は `$T/out/wr/mutations.json`）。破壊のたびに複製を元に戻した。

| 破壊 | 件数 | 検出 |
|---|---:|---:|
| 記録済みの関数・メソッド・型の定義の行で名前を変更（無作為に選択） | 20 | 20 |
| 記録済みのパス形式・ファイル名形式の参照の対象ファイルを削除 | 10 | 10 |
| 記録済みのシンボルを定義するファイルを丸ごと削除 | 10 | 10 |
| パッケージのディレクトリを移動（`internal/account`、`internal/audit`、`internal/publish`） | 3 | 3 |

パッケージの移動では、記録済みのシンボルの参照がそれぞれ 129、21、35 件 `BROKEN_REFERENCE` になり、すべてに新しい場所の候補が付いた（`record --update` で付け替えられる）。パッケージのパスはシンボル ID に含まれるため、移動はシンボルの改名と同じ扱いになる。一方、同じパッケージの中でファイルを移動しても（`internal/account/read.go` を別名に変更）、診断は変わらなかった。

### 5.2 実際の履歴: 文書から消された参照

遷移 49（2026-11-14）から HEAD までの 326 コミットのうち、文書（`docs/`、`AGENTS.md`、`README.md`）に触れる非マージコミット 111 件について、各コミットが文書から取り除いたコードスパン（同じ文書の追加行に再び現れないもの）を求め、親コミットで Stumble がそのスパンをどう扱うかを調べた（`$T/scripts/misses.py`、結果は `$T/out/replay/misses-all.txt`）。ベースラインは、遷移 49 の時点で `record` したもの（`$T/out/replay/baseline-c49.lock`）を使った。導入後、新しい参照を記録しないまま運用した場合にあたる。

取り除かれたスパンは延べ 411 件だった。親コミットでの扱いは次のとおり。

| 親コミットでの扱い | 件数 |
|---|---:|
| `BROKEN_REFERENCE`（記録済み）で検出 | 8（単独の識別子 5、パス 2、修飾名 1） |
| 単独の識別子で、通知しない（未解決または曖昧） | 231 |
| 修飾名・呼び出し形式・ファイル名の `UNRESOLVED_REFERENCE` または `AMBIGUOUS_REFERENCE` | 62 |
| 解決でき、`UNRECORDED_REFERENCE` または診断なし | 110 |

「単独の識別子で、通知しない」231 件のうち、`(not reported)` が付いた 230 件を調べた（`$T/scripts/misses2.py`、`$T/out/replay/misses2.json`）。このうち、親コミットの Go のソースに存在し（130）、Go の履歴に一度も現れず（74）、履歴にはあったが親コミットのソースにはない（26）の三つに分かれた。三つめの 26 件は、実際に消えたシンボルを文書が指し続け、次のコミットで文書から消えたものである。

- 26 件のうち 9 件はテスト関数の名前（`TestReaderEmptyTail`、`TestHoleBefore` など）で、テスト（`_test.go`）は索引に入らないため、記録されることがない。
- 6 件（`PASS`、`Suppress` 2 件、`decide_next`、`ops_next`、`wr_write_adopt`）は、Ada や C の名前が履歴の Go のコメントなどに現れただけとみられる。
- 残り 11 件が、Go の識別子として消えたものである（`emptyTail`、`toEnd`、`toHead` が各 3 文書、`progressFS`、`Adopt`）。
- ベースラインを遷移 49 より後に更新していれば、これらは、解決できていた時点で記録され、`BROKEN_REFERENCE` になっていた可能性が高い。実際に、各遷移で `record` を実行した再生（§4.1、§6）では、`emptyTail`、`toEnd`、`toHead`、`Adopt` は `BROKEN_REFERENCE` として出た。

すなわち、検出は「いつ記録したか」に左右される。導入時に `record` を一度実行しただけで、その後の新しい参照を記録しないと、新しく書かれた参照の古さは見逃される。

### 5.3 規則 C が隠すものの評価

規則 C が個別には通知しない単独の識別子 2250 組を、HEAD のソースとの関係で分類した（`$T/scripts/unreported.py`、`$T/out/wr/unreported-classified.json`）。

| 分類 | 曖昧 | 未解決 |
|---|---:|---:|
| HEAD の Go ソース（非テスト）に現れる（複数のシンボルに一致、または索引にない名前） | 294 | 821 |
| `_test.go` にだけ現れる | 0 | 816 |
| Go 以外のソースにだけ現れる（Ada、C、シェルなど） | 0 | 163 |
| どのソースにも現れない | 0 | 156 |

- 未解決のうち `_test.go` にだけ現れる 816 組のうち、667 組は `Test`、`Fuzz`、`Benchmark` で始まる名前である。文書がテスト名を多く引いているのに、索引にテストがないため、参照として検査されない。§5.2 のとおり、これらが消えても検出できない。
- 各分類から 25 組ずつ無作為に抽出し、前後の文と Go の履歴（`git log -S`）で確かめた（`$T/scripts/hidden_sample.py`、`$T/out/wr/hidden-sample.json`）。「どのソースにも現れない」25 組は、WordPress のフック、nginx の設定項目、CSS・HTML の名前、コミットのハッシュなどで、Go の識別子として古いものは 0 件だった（`TestProgressOfServer` は、文書自身が「`TestWritesOfServer` に替えた」と書いており、意図的な言及）。「Go 以外のソース」の 25 組は Ada の名前だった。「非テストの Go ソースに現れる」25 組は、多くが HTML タグ、C のラッパーの名前、JSON のキー、プロトコルの欄名などで、このリポジトリの Go のシンボルを指すとは判断できなかった。
- 結論として、規則 C は導入直後の通知を大きく減らしており（§3.2）、HEAD の時点で隠された本当に古い参照は、抽出した 75 組には見つからなかった。一方で §5.2 のとおり、履歴の中では 26 件の古い参照が隠れた。差は、記録されたかどうかと、テストが索引にないことによる。

### 5.4 検査していないもの: 呼び出し形式の引数リスト

`docs/03-storage.md` は `Backup(ctx, d, dstDir)` と書く（HEAD の 148 行目）。関数 `Backup` は遷移 63（2026-11-22）で `prepare func() error` を引数に加え、HEAD のシグネチャは `Backup(ctx, d, dstDir, prepare)` である。文書の説明は古いままである。この参照は呼び出し形式として解決されて記録されるだけで、引数の数は検査しない。この文書のセクションにリンクを張っていれば `STALE_CODE`（または `STALE_BOTH`）になるが、リンクは別の文書（`docs/09-distribution.md`）のセクションに張られていたため、この古い記述は検出されなかった。§10 の P-4。

### 5.5 見逃しの要約

| 区分 | 結果 |
|---|---|
| 記録済みの参照の対象が消えた（改名、削除、移動） | 作為的な破壊 43 件すべて検出。実際の履歴でも、記録されていたものは検出（8 件） |
| 記録されなかった識別子の古い参照 | 26 件を見逃し（うち 9 件はテスト名）。記録の頻度に依存する |
| 呼び出し形式の引数の古さ | 検査していない（実例 1 件） |
| 文章中の数値や挙動の説明の古さ | 検査の対象外（`links.toml` のリンクによる変更追跡でのみ検出できる） |

## 6. 手動承認の負担

### 6.1 方法

whiteroom の first-parent の履歴で、遷移 49（2026-11-14、コミット `73ee939`）を起点とし、HEAD までの 44 遷移（326 コミット、25 日間）を、1 コミットずつ再生した（`$T/scripts/replay.py`）。first-parent の 1 コミットは多くの場合 PR のマージで、Phase 0 の見積もりと同じ単位である。それより前は、リンクを張れる対象が足りないため使っていない。遷移 25（2026-11-03）では解決した参照が全形式で 110 件、遷移 31 では、リンクの候補（下記）を持つセクションが 4 つしかなかった（`$T/out/replay/discover-c25.txt`、`discover-c31.txt`）。

起点で `record` を実行し、`links.toml` を作って全リンクを `accept` した。以後、各コミットで `check --format json` を実行して `STALE_CODE`、`STALE_DOCUMENT`、`STALE_BOTH`、リンクの `BROKEN_REFERENCE` を数え、レビューアーが毎回承認する場合を模して `accept`（コードだけの変更は `--doc-still-accurate` 付き）を実行し、続けて `record` を実行した。承認できないリンク（見出しやシンボルが消えたもの）は、その時点でリンクから除いた。同じ作業を `watch = ["signature"]` と `watch = ["signature", "body"]` の二つのクローン（`$T/replay-*-sig`、`$T/replay-*-body`）で行った。

リンクの候補と、そこから作った二つの組を用意した。

- 候補: 起点の `discover` の出力で、修飾名または呼び出し形式により一意に解決した、エクスポートされた関数・メソッド・型。104 組（セクションとシンボルの組）ある（`$T/scripts/cands.py`）。
- 手選びの組（`manual`、19 リンク）: 候補から、一つの文書につき 1〜3 個、名前から見て文書のセクションが主題としていると判断したものを選んだ。セクションの本文を読んで確かめたわけではない（選択は `$T/scripts/mklinks.py`）。
- 自動抽出の組（`auto`、104 リンク。起点で 1 件は承認できず 103 件）: 候補すべて。セクションの記述の質は保証しない。

さらに、コードが主に変わり、文書がほぼ変わらない場合を見るために、caddy で AGENTS.md の 6 個の主要なシンボル（`caddy.Context`、`caddy.RegisterModule()`、`caddy.App`、`caddy.Module`、`caddy.AdminRouter`、`caddytest.Tester`）にリンクを張り、AGENTS.md の追加（2026-04-17）から HEAD までの 361 遷移を再生した。

### 6.2 結果（whiteroom、44 遷移）

出力は `$T/out/replay/summary.json` と `$T/out/replay/run-*/result.json`。「コード起因」は `STALE_CODE` と `STALE_BOTH` の合計である。

| 組 | 監視 | 起点のリンク数 | コード起因の再確認 | `STALE_DOCUMENT` | 再確認の総数 | 再確認が出た遷移 | リンク切れ |
|---|---|---:|---:|---:|---:|---:|---:|
| 手選び | `signature` | 19 | 2（1 リンク） | 99 | 101 | 31/44 | 8 |
| 手選び | `signature` + `body` | 19 | 6（4 リンク） | 95 | 101 | 31/44 | 8 |
| 自動 | `signature` | 103 | 4（3 リンク） | 806 | 810 | 37/44 | 37 |
| 自動 | `signature` + `body` | 103 | 13（11 リンク） | 797 | 810 | 37/44 | 37 |

- 「再確認の総数」は、リンクごとに数えた（グループ化された `STALE_DOCUMENT` は、リンクの数だけ数える）。`stumble accept --section` でセクションごとにまとめると、`STALE_DOCUMENT` は手選びで 58 回、自動で 103 回の操作になる。
- コード起因の再確認は、`signature` + `body` が `signature` の 3.0 倍（手選び）、3.25 倍（自動）で、Phase 0 の見積もり（文書参照シンボルで 5.58 倍、全シンボルで 4.68 倍）より小さい。
- 再確認の総数は、`signature` と `signature` + `body` で同じである（101 と 101、810 と 810）。body の変更を含むコード起因の再確認は、すべて同じ遷移で文書のセクションも変わっていたため、`STALE_DOCUMENT` が `STALE_BOTH` に置き換わっただけだった（whiteroom では、コードと文書が同じ PR で変わる）。
- 全体の 94% 以上（手選び 95/101、自動 797/810）は `STALE_DOCUMENT` である。文書のセクションが頻繁に編集されるためで、再確認の負担の大部分は、監視対象を `signature` と `body` のどちらにするかでは決まらない。
- リンク切れの 37 件のうち 36 件は、遷移 92（`da4fe62`、用語の統一）の一つのコミットで、見出しから「案」が取れたことによる（§10 の P-1）。

Phase 0 の見積もり（`signature` の要求 33 件、`signature` + `body` の要求 184 件、92 遷移、文書参照のシンボル 515 件）との直接の比較は、対象が違うためできない。リンクごと、100 遷移あたりに直すと次のとおり。

| 見積もり | `signature` | `signature` + `body` | 比 |
|---|---:|---:|---:|
| Phase 0（文書参照シンボル 515 件、92 遷移） | 0.070 | 0.388 | 5.58 |
| 試験運用、自動の組（コード起因、延べ 4373 リンク遷移） | 0.091 | 0.297 | 3.25 |
| 試験運用、手選びの組（延べ 828 リンク遷移） | 0.242 | 0.725 | 3.0 |

数値は、リンク 1 件・100 遷移あたりのコード起因の再確認である。手選びの組は中心的なシンボルを選んだため、比率が高い。Phase 0 の見積もりより自動の組が近い。差の一因は、Phase 0 が 515 件のうちほとんど変わらないシンボルを含むことと、試験運用の窓が 44 遷移と短く、件数が小さい（4 と 13）ことである。

### 6.3 結果（caddy、361 遷移）

6 リンク、延べ 2166 リンク遷移で、`signature` は 0 件、`signature` + `body` は 1 件（遷移 2814、`caddy.Context` の `STALE_CODE`、body のみ）だった。リンクしたセクションは再生の間に変わらなかったため、`STALE_DOCUMENT` は 0 件である。コード起因は、`signature` + `body` でも 100 遷移・リンク 1 件あたり 0.046 件と少ない。

### 6.4 評価

- 既定の `watch = ["signature"]` を変える理由は見つからなかった。ただし Phase 0 の見積もりほど、`body` を加える負担は大きくない。コードと文書を同じ PR で更新する運用では、`body` を監視しても再確認の総数はほとんど増えず、`STALE_BOTH` として「コードも変わった」ことを示す効果が主になる。
- 負担の大部分は `STALE_DOCUMENT` で、セクションの編集に対する過敏さが原因である（§8、§10 の P-3）。

## 7. 解析時間

`$T/scripts/timeit.py` で、同じ作業ツリーに対し `check` を 3 回実行した壁時計時間の中央値を取った。`stumble` は毎回プロセスを起動し、キャッシュを持たない。

| コーパス | コマンド | 3 回の測定（秒） | 中央値（秒） |
|---|---|---|---:|
| whiteroom（Go 437 ファイル、シンボル 13013、文書 32 ファイル） | `check`（記録後、リンクなし） | 0.390、0.374、0.384 | 0.384 |
| 同 | `check --format json` | 0.366、0.360、0.386 | 0.366 |
| 同 | `discover` | 0.382、0.373、0.383 | 0.382 |
| 同 | `status` | 0.376、0.378、0.374 | 0.376 |
| 同 | `check`（66 リンク、`signature`） | 0.493、0.412、0.348 | 0.412 |
| 同 | `check`（66 リンク、`signature` + `body`） | 0.375、0.374、0.393 | 0.375 |
| caddy（Go 230 ファイル、シンボル 4734、文書 5 ファイル） | `check`（記録後） | 0.131、0.134、0.129 | 0.131 |
| 同 | `discover` | 0.133、0.135、0.134 | 0.134 |
| 同 | `status` | 0.131、0.131、0.137 | 0.131 |

機械は §2.2 のとおり。この規模では、全体の再解析が 0.4 秒以下に収まる。永続キャッシュ（`cache.db`、Phase 2）の必要性は、少なくともこの規模の Go リポジトリでは見えない。Go のファイルが 1000 を超える規模では測っていない。

## 8. AST の変更と実際の仕様乖離（別指標）

§6 の自動抽出の組（`signature` + `body`）で、コード起因の再確認（`STALE_BOTH`）が出た 13 件について、そのコミットのコードの差分と、文書の差分を見た（`$T/scripts/drift_sample.py`）。ここでの「仕様乖離」は、シンボルの署名または挙動が実際に変わり、文書の記述が影響を受けうることをいう。判断は目視であり、小さい標本である。

| 判定 | 件数 | 内容 |
|---|---:|---|
| 署名の変更（引数・戻り値） | 4 | `Create`・`Open`（`dir` から `ctx` と `Dialer` へ）、`Backup`（2 回。`Dialer` を取る形への変更と `prepare` 引数の追加） |
| 挙動の変更（本体） | 9 | `DropIndexRow`（監査の記録を足す）、`Snapshot`（`ctx` に結び付く）、`VerifyAudit`（2 回。ヘッドの検査、削除の記録）、`ReadAudit`（2 リンク。印を読み飛ばす）、`ImportWith`（`Trial` 指定）、`admin.New`（`TempDir` が必須）、`Import#Media`（翻訳の結合） |
| 整形・コメントだけで発火したもの | 0 | |
| 文書の差分に、そのシンボルの名前を含む行がある | 11/13 | 含まない 2 件は、`ReadAudit` の管理 API の節（挙動の変更は内部の読み飛ばしで、その節の記述に影響しない可能性が高い）と、遷移 63 の `Backup`（引数の追加。節は変更されたが `Backup` の引数には触れておらず、§5.4 の古い記述が別の文書にある） |

- AST（署名と本体の正規化）の変更が、実際の署名・挙動の変更と一致した割合は 13/13 で、整形による発火はなかった。ただし 11/13 は文書の対応する記述も同時に更新されており、乖離が「実際に放置された」例は、リンクされたセクションの中では、`Backup` の 1 件だけである（そのうち古い記述は別の文書に残っていた）。
- 逆方向（文書が実際には古くなっているのに、AST の変更として検出されない）は、リンクの対象外のもの（§5.4）、定数の値の変更を `signature` で監視しているもの（Phase 0 で確認済み）を除き、この標本では見つからなかった。網羅的な調査ではない。
- `STALE_DOCUMENT` について: 手選びの組の 99 件のうち、文書のファイルの差分（セクションに限らず、ファイル全体）に対象のシンボル名を含む変更行があったのは 30 件（30%）で、残りの 69 件（70%）は対象に触れない編集だった（`$T/scripts/docdrift.py`。ファイル全体の差分で数えているため、実際にセクション内でシンボルに触れた件数はこれ以下になる）。セクションの変更は、対象のシンボルの記述が古くなったことを意味しない場合が大半である。

## 9. §3.3 の特徴の評価

[`init-plan.md`](init-plan.md) §3.3 の表に挙げた、drift との設計の違いが運用上の価値を持つかを、試験運用の証拠で評価する。

| 特徴 | 証拠 | 評価 |
|---|---|---|
| ドキュメント側の単位を見出しセクションにする | 親が子を含まないため、子だけの変更で親のリンクは変わらない（AC-13）。whiteroom は 140 セクション。一方で、見出しの一括変更でリンク 36/103 が切れた（P-1）。セクションの変更の 70% は対象のシンボルに触れない編集だった（§8） | 粒度として有効。ただし ID の安定性と、変更の検出の過敏さに対策が要る（P-1、P-3） |
| コード側をファイルパスに依存しないシンボル ID で識別する | 同じパッケージ内のファイルの移動は診断に影響しなかった。パッケージの移動はシンボル ID を変えるが、参照切れに新しい場所の候補が付いた（129/129、21/21、35/35） | 有効。ファイルの整理に強い。パッケージの移動は検出して候補を示す設計で、実用的 |
| 監視する指紋を `signature` と `body` からリンクごとに選ぶ | コード起因の再確認は `body` を加えると 3.0〜3.25 倍（Phase 0 の見積もりは 4.7〜5.6 倍）。whiteroom では再確認の総数は変わらない（§6） | 有効。既定の `signature` を維持してよい。選べること自体は、コードだけが変わる運用（caddy）で意味がある |
| ドキュメント側の変更も検出し、暗黙に承認しない | `STALE_DOCUMENT` が全体の 94% 以上を占める。実際の編集を検出しているが、対象に触れない編集が多い（§8） | 検出は正しいが過敏。負担の最大の要因。セクション単位の一括承認（`accept --section`）が必要で、現にそのように動く |
| 文書内の参照を発見・解決し、記録する | 参照は明示リンクの約 480 倍（Phase 0）。記録後の BROKEN は、作為的な破壊で 43/43、履歴で 8 件検出（§5）。偽の `BROKEN_REFERENCE`（意図的な言及）は 8/9（§4.1） | 有効。記録の頻度に依存する（§5.2）。過去の記述の扱いが課題（P-2） |
| 未記録、未承認、解析不完全を正常と区別する | whiteroom に Go 以外のファイル 103 件（Ada 66、HTML 20 など）があり、`status` が示す。`UNRECORDED_REFERENCE` 1047 件、`UNREVIEWED_LINK` は導入時に一括で出る | 区別は有用。ただし導入直後の件数が多く、通知の集約が要る（P-7） |
| アナライザー境界 | Ada のアナライザーがないため、Ada の名前 9 件が通知に出た。参照の文脈からは Ada のファイルを見ていることが分かる | 境界の価値は、未対応言語の名前を「解決できない」ではなく「未対応」と示せることにある。現状はまだ示せていない（P-5） |

この複雑さ（シンボル索引、参照解決、アナライザー境界）に見合う価値は、少なくともシンボル ID・記録・セクションの変更追跡の三つで確認できた。簡素化の対象にすべき仕組みは見つからなかった。

## 10. 試験運用で見つかった課題と Phase 2 への提案

提案は設計の変更であり、本書では実装しない。`init-plan.md` §15 の Phase 2 に候補として反映した。

| ID | 課題 | 証拠 | 提案 |
|---|---|---|---|
| P-1 | セクション ID が見出しに依存する | 用語の統一の 1 コミット（遷移 92）で、リンク 36/103（手選びは 8/19）が `BROKEN_REFERENCE` になった | 改名の候補検出（§5.1、既存の Phase 2 項目）を、見出しの本文の類似度で行う。`links.toml` に明示的な永続 ID を書く記法も検討する |
| P-2 | 過去の記述として名指しした参照（「前の `Adopt` は、消した」）が `BROKEN_REFERENCE` になる | 履歴の再生の `BROKEN_REFERENCE` 9 件のうち 8 件。`useOwn`、`Adopt` は HEAD にも残る。抑制は `[[ignore]]` を一件ずつ書くしかない | 記録した参照を「意図的な言及」として承認する操作（`baseline.lock` に状態を保存する）を検討する。キーワードによる自動判定は言語依存のため行わない |
| P-3 | セクション全体のハッシュは、活発に編集される文書では過敏である | `STALE_DOCUMENT` が再確認の 94% 以上。その 70% は対象のシンボルに触れない編集 | リンクが指す参照を含む段落・リスト項目に限ったフィンガープリントを選べるようにする（`links.toml` のキー、例えば `doc_scope`）。既定の変更は、別の測定を経て決める |
| P-4 | 呼び出し形式の引数リストを検査しない | `Backup(ctx, d, dstDir)` が HEAD まで古いまま（§5.4） | 呼び出し形式の参照で、引数の個数を解決先の関数の引数の個数と照合し、不一致を通知する。構文だけで可能（可変長引数と受け手を考慮） |
| P-5 | 未対応言語の名前が `UNRESOLVED_REFERENCE` になる | Ada の `Core.*` が通知 9/50（18%）。リポジトリには Ada のファイルがある | 先頭の語が、アナライザーのない言語のディレクトリやパッケージ名と一致する参照を、`UNRESOLVED_REFERENCE` ではなく `unsupported`（`ANALYSIS_INCOMPLETE` の対象）として扱う |
| P-6 | テストの名前が参照として検査されない | `Test*`・`Fuzz*`・`Benchmark*` の名前 667 組が未解決で隠れる。履歴では古い 9 件を見逃した | `_test.go` のうち、テスト関数だけを索引に加える（フィンガープリントの対象にはしない）。§6.7 の対象範囲の見直しになるため、Phase 2 の判断事項とする |
| P-7 | 導入直後の通知が多い | 記録前 1322、記録後 275。84% は参照ではない（§4.2） | `check` の人間向けの出力で、通知を文書ごと・形式ごとに集約する（`--verbose` で個別）。`stumble init` の出力に、走査されていない Markdown（`.github/*.md` など）の数を示す |
| P-8 | 標準ライブラリ・システムコールの名前が `UNRESOLVED_REFERENCE` になる | 50 件中 14 件（`net.Pipe`、`flock(2)` など） | Go の標準ライブラリのパッケージ名（`net`、`os`、`fs`、`time` など）は組み込みの一覧で外部として扱い、`name(<数字>)` の形は man のセクション表記として参照にしない |
| P-9 | 記録の頻度が検出を左右する | 遷移 49 の記録だけで運用すると、その後に書かれた参照の古さ 26 件が `BROKEN_REFERENCE` にならない | `check` が未記録の参照の増加を CI で失敗にする方法（`record --check` のような、書き込まない確認）を用意する。運用の手順に `record` を含める |
| P-10 | 記録済みの単独の識別子の解決の誤り | 25 件中 1 件（`By`）が別のものに解決された | `record` が単独の識別子を記録する前に、同名のフィールド・メソッドがある場合の警告を検討する（優先度は低い） |
| P-11 | 作為的でない移動で参照が壊れた場合の付け替え | パッケージの移動はすべて候補が付き、`record --update` で付け替えられる | 現行の設計で足りる。追加の変更は不要 |
| P-12 | 既定の除外が、文書として指定したファイルを隠す | caddy の `.github/CONTRIBUTING.md` は、`documents` に書いても除外される。本当に切れた 2 件は設定を変えるまで見えなかった | `[scan] documents` に明示したパスは、除外の `**/.*/**` より優先する、または `init` が既定の走査対象に `.github/*.md` を含める |

## 11. `init-plan.md` への反映

- §16: 試験運用を実施した旨と結果の要約、本書へのリンク。
- §17 の「解析の完全性と CI の失敗ポリシーの初期値」: 初期値を確定した。`BROKEN_REFERENCE` は `error`、`ANALYSIS_INCOMPLETE` と `STALE_*` は `warning`、ほかは `notice`、`fail_on = "error"`（現行の既定）を維持する。whiteroom の導入直後は終了コード 0、caddy は本当に切れた 2 件で終了コード 1 になり、導入時の誤った失敗はなかった。ただし、運用中の記録済みの参照の `BROKEN_REFERENCE` には意図的な言及が多いため（8/9）、P-2 を Phase 2 の項目にした。
- §15 の Phase 2: P-1 から P-9、P-12 を候補として追加した。
- §8.1: 既定の `signature` を維持する根拠に、試験運用の結果を一文加えた。

`docs/phase1.md` の Status と §6 の完了条件も、本書への参照を含めて更新した。

## 12. 限界

- 標本が小さい。whiteroom は 1 人のプロジェクトで、文書は設計書（日本語）、履歴は約 7 週間である。caddy の文書は 5 ファイルで、参照の数が少ない。他の様式（変更履歴、ADR、API リファレンス）や、複数人が編集する文書には当てはまらない可能性がある。
- 手選びのリンクは、名前から判断して選んだ。セクションの本文を読んで、本当にそのシンボルを説明しているかは確かめていない。自動抽出の組は、質を保証しない。
- first-parent の 1 コミットは PR のマージで、1 PR 内でコードと文書が別のコミットで更新される場合の再確認は見えない。コミット単位で見ると、コードだけの再確認がもっと出る可能性がある。
- 誤検知と古い参照の分類は目視による。判断の根拠は §4.2 の表と `$T/out/wr/fp-sample-classified.json` に残した。
- 見逃しの調査は、文書から取り除かれたスパンを基準にしている。文書にまだ残っている古い参照のうち、一度も解決できず、取り除かれてもいないものは、網羅的には調べていない（§5.3 の抽出は 75 組）。
- 解析時間は Go のファイル数が 500 に満たないリポジトリで測った。
- 試験運用で見つかった実装の不具合はなかった。そのため、コードの修正も回帰テストの追加もない。

## 13. 再現手順

```sh
T=/tmp/claude-1000/-home-shutx-github-stumble/e9412c60-6009-4de8-a99a-2c3b63a931bd/scratchpad/trial
cd /home/shutx/github/stumble
nix develop -c go build -o $T/bin/stumble ./cmd/stumble

# 複製（元のリポジトリは読み取りだけ）
git clone --no-local /home/shutx/github/whiteroom $T/whiteroom
git clone --no-local /home/shutx/github/caddy $T/caddy

# §3 whiteroom
cd $T/whiteroom
$T/bin/stumble init
$T/bin/stumble check --format json > $T/out/wr/check-default-before-record.json
$T/bin/stumble discover > $T/out/wr/discover-default.txt
$T/bin/stumble record
$T/bin/stumble check --format json > $T/out/wr/check-default-after-record.json

# §3 caddy（config.adjusted.toml は .stumble/config.toml に置く）
cd $T/caddy
$T/bin/stumble init
cp $T/out/cd/config.adjusted.toml .stumble/config.toml
$T/bin/stumble check --format json > $T/out/cd/check-adjusted-before-record.json
$T/bin/stumble record
$T/bin/stumble check --format json > $T/out/cd/check-adjusted-after-record.json

# §4.2 無作為抽出、§5.3 規則 C の分類（Python は -I で実行）
cd $T
python3 -I scripts/sample.py
python3 -I scripts/unreported.py whiteroom out/wr/discover-default.txt out/wr/unreported-classified.json
python3 -I scripts/hidden_sample.py

# §5.1 作為的な破壊（$T/mut は $T/whiteroom の複製に .stumble を写したもの）
python3 -I scripts/mutate.py

# §5.2 履歴の中の見逃し
git -C whiteroom rev-list --first-parent --reverse HEAD > out/wr/chain.txt
python3 -I scripts/misses.py $(cat out/replay/doccommits.txt) > out/replay/misses-all.txt
python3 -I scripts/misses2.py

# §6 履歴の再生（リンクの組は scripts/mklinks.py が $T/out/replay/discover-c49.txt から作る）
python3 -I scripts/replay.py replay-manual-sig 49 out/replay/links-manual-sig.toml out/replay/run-manual-sig
python3 -I scripts/replay.py replay-manual-body 49 out/replay/links-manual-body.toml out/replay/run-manual-body
python3 -I scripts/replay.py replay-auto-sig 49 out/replay/links-auto-sig.toml out/replay/run-auto-sig
python3 -I scripts/replay.py replay-auto-body 49 out/replay/links-auto-body.toml out/replay/run-auto-body
CHAIN=out/cd/chain.txt CONFIG=out/cd/config.adjusted.toml \
  python3 -I scripts/replay.py replay-caddy-sig 2478 out/replay/links-cd-sig.toml out/replay/run-caddy-sig
python3 -I scripts/stats.py

# §7 解析時間
python3 -I scripts/timeit.py whiteroom "whiteroom check (after record)" out/wr/timing.txt check
```

出力の対応: §3 は `out/wr/check-default-*.json`、`out/cd/check-adjusted-*.json`、`out/wr/check-noexclude-*.json`。§4 は `out/wr/fp-sample-classified.json`、`out/replay/run-manual-sig/result.json`。§5 は `out/wr/mutations.json`、`out/replay/misses-all.txt`、`out/replay/misses2.json`、`out/wr/unreported-classified.json`、`out/wr/hidden-sample.json`。§6 は `out/replay/summary.json`。§7 は `out/wr/timing.txt`、`out/cd/timing.txt`。
