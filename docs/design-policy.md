# springboot-dev プラグイン 設計方針

Spring BootのREST APIプロジェクトで、設計・テスト（UTとIT）・実装・レビューを、テスト先行で進めるClaude Codeプラグインの設計方針です。

- 状態：方針合意済み。ゲートコマンドのG0、G2、G3、G5と、進行役のskill、実装・UTのエージェントを実装済み
- 最終更新：2026-12-27

## 1. 目的と前提

各リポジトリの実装規約とアーキテクチャに沿って、APIの設計から実装、レビューまでを一貫した手順で進められるようにします。

- 対象は複数のSpring Bootリポジトリで、**レイヤ構造はリポジトリごとに異なる**
- 進行役のskillが、フェーズごとに専用のエージェントへ作業を任せる（オーケストレーション方式）
- フェーズの合否は**決定論的なゲート**で決める。Goで実装したゲートコマンドの終了コードで判定し、エージェントの「完了しました」という報告は判定に使わない

## 2. 基本方針

1. **手順はプラグイン、規約は各リポジトリで管理する。** 別のAPIプロジェクトに持っていくと変わるものはリポジトリ側、変わらないものはプラグイン側に置く。
2. **プラグインにレイヤ名を書かない。** 「Serviceに実装する」ではなく「`architecture/index.md`で定められた層に配置する」と書く。
3. **リポジトリごとの違いは設定ファイルで吸収する。** プラグインが前提にするのは設定ファイルの形式だけとする。
4. **機械で検証できるルールはゲートで検証する。** 文書に書いただけでは、守られる保証がないため。
5. **エージェント間の受け渡しはファイルで行う。** エージェントは会話の文脈を共有しないため。中断した作業の再開もしやすくなる。

## 3. 構成

### 3.1 プラグイン（このリポジトリ）

リポジトリのルートを、そのままプラグインのルートとします。

```
plugin_sample/
├── .claude-plugin/
│   ├── plugin.json
│   └── marketplace.json           # 各リポジトリからインストールするための定義
├── skills/implement-api/
│   ├── SKILL.md                   # 進行役：フェーズ順、委譲先、差し戻し条件
│   ├── references/
│   │   ├── phases.md              # 各フェーズの入力、出力、完了条件
│   │   ├── gate-failures.md       # ゲート失敗時の対処と差し戻し先
│   │   ├── common-rules.md        # 全リポジトリ共通のルール
│   │   ├── events.md              # イベントの発行と受け取り（イベントを扱うときだけ読む）
│   │   ├── validation.md          # リクエストの検証（受け取るときだけ読む）
│   │   ├── files.md               # ファイルの扱い（扱うときだけ読む）
│   │   ├── integration-tests.md   # 結合テストの選び方と書き方
│   │   └── external-calls.md      # タイムアウトとリトライ（外部サービスを呼び出すときだけ読む）
│   ├── assets/
│   │   ├── design.template.md     # 設計書のひな形
│   │   ├── architecture-index.template.md
│   │   ├── config.schema.json     # 設定ファイルの形式
│   │   └── review.schema.json     # レビュー結果の形式
│   ├── scripts/
│   │   └── gate/                  # ゲートコマンド（Go、標準ライブラリのみ）
│   │       ├── go.mod
│   │       ├── main.go            # ゲート実行の唯一の入口
│   │       ├── config.go          # 設定ファイルの読み込みと検証
│   │       ├── state.go           # state.json の管理
│   │       ├── checks.go          # G0、G3の判定
│   │       ├── testfirst.go       # G2の判定と、テストの固定
│   │       ├── integration.go     # 設計書の結合テストと、実行結果の照合
│   │       ├── mergerequest.go    # G5の判定
│   │       └── *_test.go
│   └── evals/                     # skill自体のテスト
├── agents/
│   ├── code-scout.md              # 既存コードの調査（Haiku）
│   ├── api-designer.md
│   ├── api-implementer.md
│   ├── unit-tester.md             # 骨組みとUT
│   ├── integration-tester.md      # IT
│   └── code-reviewer.md           # 編集権限なし
├── hooks/hooks.json               # ゲート未通過のまま終了するのを防ぐ
└── docs/design-policy.md          # この文書
```

### 3.2 各Spring Bootリポジトリ

```
your-api/
├── CLAUDE.md                      # 各ルールへのリンクだけ
├── .claude/springboot-dev.json    # ルールの場所、コマンド、閾値
├── docs/
│   ├── architecture/
│   │   ├── index.md               # 目次と必須ルール
│   │   └── layers.md など         # 詳細ルール
│   ├── design-rules.md            # API、DB、エラー、トランザクション境界の決め方
│   ├── coding-rules.md            # 命名、DTO変換、例外、ログの書き方
│   └── testing-rules.md           # UTの対象範囲、モック方針、命名
├── src/test/java/.../ArchitectureTest.java
└── .work/<task-id>/               # 実行時の成果物（gitignore対象）
    ├── state.json                 # 現在のフェーズ、リトライ回数
    ├── context.md                 # 参考にする既存コードの場所
    ├── design.md
    ├── review.json
    └── gates/                     # 各ゲートの結果ログ
```

## 4. 設定ファイル

`.claude/springboot-dev.json`に、フェーズごとに読むルールと実行するコマンドを書きます。ゲートはこのコマンドを実行するだけなので、レイヤ構造やビルドツールの違いを意識しません。

```json
{
  "rules": {
    "design": ["docs/architecture/index.md", "docs/design-rules.md"],
    "implement": ["docs/architecture/index.md", "docs/coding-rules.md"],
    "unitTest": ["docs/testing-rules.md"]
  },
  "commands": {
    "compile": "./gradlew compileJava",
    "lint": "./gradlew checkstyleMain",
    "architecture": "./gradlew test --tests '*ArchitectureTest'",
    "unitTest": "./gradlew test jacocoTestReport"
  },
  "testResults": "build/test-results/test",
  "coverage": {
    "line": 80,
    "report": "build/reports/jacoco/test/jacocoTestReport.xml"
  },
  "mergeRequest": {
    "target": "origin/main",
    "generated": ["gen/**"]
  }
}
```

値は記入例です。正式な項目は`config.schema.json`の作成時に確定します。

UTとITで置き場所や実行コマンドが分かれているリポジトリでは、次の項目を加えます。UTがGroovy、ITがJUnitの場合の例です。

```json
{
  "rules": {
    "unitTest": ["docs/unit-test-rules.md"],
    "integrationTest": ["docs/integration-test-rules.md"]
  },
  "commands": {
    "compile": "./gradlew compileJava compileTestGroovy compileIntegrationTestJava",
    "unitTest": "./gradlew test",
    "integrationTest": "./gradlew integrationTest jacocoTestReport -x test"
  },
  "testSources": ["src/test", "src/integrationTest"],
  "testResults": "build/test-results/test",
  "integrationTestResults": "build/test-results/integrationTest"
}
```

- `rules.integrationTest`は、ITの規約がUTと分かれている場合に書く。省略すると、ITの担当も`rules.unitTest`の文書を読む。
- `testSources`は、テストの置き場所である。省略すると`src/test`になる。テストの固定、新しいテストの判別、MRのテスト行数の集計に使うため、書き漏らすと、そこにあるテストの書き換えを検出できない。
- `commands.integrationTest`と`integrationTestResults`は、両方を書くか、両方を省略する。省略した場合は、`commands.unitTest`でITも実行する。
- `commands.integrationTest`には`-x test`を付け、UTのタスクを実行しない。G2ではUTが未実装のために失敗する。`integrationTest`や`jacocoTestReport`が`test`に依存していると、先に`test`が失敗し、ITが実行されないことがある。UTは直前に`commands.unitTest`で実行しているため、省いても確認は漏れない。
- カバレッジのレポートは、後に実行する`commands.integrationTest`で作る。UTとITを合わせて測る場合は、両方の実行データを集計するようにビルドを設定する。

## 5. フェーズとゲート

| ゲート | 担当 | 判定内容 | 失敗時 |
|---|---|---|---|
| G0 事前チェック | ゲートコマンド | 設定ファイル、参照先のルール、ArchUnitテストがある。`.work/`がgitの除外対象になっている | 停止し、不足を人に伝える |
| G1 設計 | `api-designer` | 設計書の必須項目が埋まっている、記載したルールIDが実在する、人が承認した | 設計に戻す |
| G2 テスト（Red） | `unit-tester`、`integration-tester` | コンパイルが成功する、変更していないテストが成功する、新しいテストが未実装のために失敗する、設計書のITがすべて実行されている | テストに戻す |
| G3 実装（Green） | `api-implementer` | 静的解析、ArchUnit、全テストが成功する、カバレッジが閾値以上、`@Disabled`の追加がない、G2の後にテストが変更されていない、設計書のITがすべて実行されている | 実装またはテストに戻す |
| G4 レビュー | `code-reviewer` | `review.json`が形式どおりで、重大な指摘が0件 | 指摘の対象フェーズに戻す |
| G5 MR作成前 | ゲートコマンド | コミット済みの変更行数が上限以内である（5.2を参照） | MRを分割する |

- `state.json`を更新するのはゲートコマンドだけとする。
- 前のゲートに合格していなければ、次のゲートは実行できない。ゲートを再実行すると、それ以降のゲートの合格は取り消される。
- 同じゲートで3回続けて失敗したら停止し、人に判断を求める。再開するには、人が原因を確認してから`reset`を実行する。G0は回数の対象にしない。
- `@Disabled`の追加は、最初にG0を実行した時点のコミットと比べて検出する。JUnit 4の`@Ignore`と、Spockの`@IgnoreRest`、`@IgnoreIf`、`@PendingFeature`、`@Requires`なども対象とする。
- G0は、ルールがない状態でLLMが一般的な構成を推測して実装するのを防ぐために設ける。
- G4の指摘はLLMが出すため、決定論的に判定できるのは形式と件数だけである。機械で検証できるルールはG3までに寄せ、G4では設計意図や責務の分け方など、機械で判定できないものを見る。

### 5.1 ゲートの実行方法

```sh
go run -C "${CLAUDE_SKILL_DIR}/scripts/gate" . \
  -project "$PWD" g2 <task-id>
```

`g2`の部分には`g0`、`g2`、`g3`、`g5`、`reset`を指定します（`g1`と`g4`は段階4で追加）。実行する環境にはGo 1.22以降が必要です。

| 最終行 | 意味 | 終了コード |
|---|---|---|
| `RESULT: PASS` | 合格 | 0 |
| `RESULT: FAIL` | 不合格。差し戻す | 1 |
| `RESULT: ERROR` | 使い方や環境の誤り | 2 |
| `RESULT: STOP` | 停止。人の判断を待つ | 3 |

`go run`では0以外の終了コードがすべて1になります。`FAIL`、`ERROR`、`STOP`を区別するには最終行を見ます。

### 5.2 MRのサイズ

MR（GitHubではPR）の変更行数は、原則として次の上限以内にします。レビューしやすい大きさに保つためです。

| MRの内容 | 上限 |
|---|---|
| テストの変更を含まない | 400行 |
| テストの変更を含む | テストと合わせて700行 |

- 変更行数は、追加行と削除行の合計とする。マージ先から分岐した後の、コミット済みの変更を数える。
- ドキュメントは数えない。`*.md`、`*.adoc`、`docs/`配下のファイルを対象とする。
- 自動生成コードは数えない。場所は、各リポジトリの設定ファイルの`mergeRequest.generated`に書く。
- 上限は全リポジトリ共通とし、設定ファイルでは変更できない。
- 分割する場合は、積み重ねたPR（stacked PR）にする。1本のPRを1つのタスクとし、PRごとに全ゲートを通す。G5は`-target`で1つ前のブランチと比べる。
- 上限を超えたらMRを分割する。分割できない場合は、人が例外を認めるかどうかを判断する。
- 上限を超えそうな機能は、設計の時点でMRの分け方を決める。

### 5.3 テスト先行

テスト駆動開発（TDD）の考え方をもとに、テストをまとめて先に書く方式です。1件ずつ書いて通すことを繰り返す、一般的なTDDとは異なります。

実装より先に、`unit-tester`が本体の骨組みとUTを書き、続けて`integration-tester`がITを書きます。両方がそろってから、G2で1回だけ判定します。期待する動作を、実装から独立して決めるためです。

- 1件ずつRedとGreenを繰り返さず、テストをまとめて書く。エージェントは往復のたびに文脈を読み直すため、繰り返すとトークンの消費が増える。
- 設計の時点で、メソッドのシグネチャまで決める。
- G2に合格すると、テストの置き場所（`testSources`）にある全ファイルのハッシュを記録する。G3は、記録との違いがあれば不合格にする。実装担当がテストを書き換えて通すことを防ぐためである。
- 未実装とは別の原因による失敗は、Redと認めない。Springの起動の失敗と、存在しないメソッドや項目の参照を対象とする。Groovyは後者をコンパイルで検出せず、テストの書き間違いが「未実装による失敗」に見えるためである。
- 新しいテストが失敗することの確認は、1タスクにつき1回とする。実装後に足したテストは最初から成功するため、2回目以降のG2はテストの固定だけをやり直し、前回からの変更を一覧で出す。
- リファクタリングなど動作を変えない変更では、G2に`-no-behavior-change`を付ける。すべてのテストが最初から成功していることを確かめる。

### 5.4 結合テスト

APIの入口からDBや外部サービスの代役までを通すITも、実装より先に書きます。

- UTとは担当を分ける。UTがGroovy、ITがJUnitのように、言語や規約が異なるリポジトリがあり、1つの担当に両方を持たせると、指示と読む規約が膨らむためである。担当が増えると設計書などを読む量も増えるため、ITが「対象外」のMRでは`integration-tester`を呼ばない。
- DBの動作はITだけで確かめ、UTではDBに接続しない。
- 分岐は網羅せず、同値分割で選ぶ。1つの同値クラスにつき代表を1件とし、境界値と分岐はUTで確かめる。
- 設計書の表に`IT-01`のようなIDで書き、テスト名に`<task-id>_IT01`を含める。G2とG3は、表のIDと実行されたテストを照合する。書き忘れ、スキップ、設計書にないITは不合格にする。
- ITが不要なMRでは、設計書に`対象外: 理由`と書く。理由の妥当性は機械では判定できないため、設計の承認で人が確かめる。
- ITを含むMRの分け方は、設計の時点で決める。骨組み、UT、IT、本体は1本のMRにまとめ、分ける場合は動く機能の単位にする。
- 実行のコマンドは、リポジトリの構成に合わせる。もともと分かれているリポジトリでは、設定ファイルで別々に指定する（4を参照）。分かれていないリポジトリでは、ITだけで1分を超えるか、DBのコンテナなどが必要になるまで分けない。サンプルでは、ITを除いても全テストの時間がほとんど変わらないためである（34秒が33秒）。
- 探索的テストは、ゲートに含めない。結果が実行のたびに変わり、決定論的に判定できないためである。後の段階で、任意の工程として検討する。

### 5.5 トークンの節約

- 既存コードの調査は、Haikuで動く`code-scout`が1回だけ行い、場所の一覧を`context.md`に書く。設計、テスト、実装の担当が共通で使い、同じ調査を繰り返さない。
- 規約の文書は短く、条件の抜けが規約違反につながるため、要約させずに各担当が直接読む。
- テストと実装の担当は、メインと同じモデルを使う。より小さいモデルへの変更は、消費量と差し戻しの回数を計測してから決める。

## 6. ルールの書き方

### 6.1 目次と詳細を分ける

文書の巨大化を避けるため、`architecture/index.md`を目次とし、詳細は別ファイルに分けます。見出しだけではどれを読むべきか判断できないため、「要点」と「読む条件」を添えます。

```markdown
# アーキテクチャ

## 必ず守ること
- A-01: 依存方向は Controller → Service → Repository のみ
- A-02: Entityをレスポンスとして返さない

## 詳細ルール
| ファイル | 要点 | 読む条件 |
|---|---|---|
| layers.md | 各レイヤの責務と依存方向 | 常に |
| packages.md | クラスの配置先 | クラスを新規作成するとき |
| transaction.md | トランザクション境界 | DBを更新するとき |
```

上は3層構成のリポジトリの例です。

- 階層は1段までとし、詳細ファイルからさらに別の詳細ファイルを参照しない。
- 常に一緒に読む内容は、1つのファイルにまとめる。
- 重要なルールは`index.md`に直接書く。

### 6.2 ルールIDと検証手段を付ける

各ルールにIDと検証手段を併記し、どのルールが機械で検証されていないかを把握できるようにします。

| ルールの例 | 検証手段 | ゲート |
|---|---|---|
| ControllerからRepositoryを直接呼ばない | ArchUnit | G3 |
| `@Transactional`はService層だけに付ける | ArchUnit | G3 |
| URLは複数形のケバブケースにする | OpenAPI定義の検査 | G1 |
| 責務の分け方が妥当である | 人の承認、レビュー | G1、G4 |

### 6.3 優先順位

`common-rules.md`とリポジトリ側のルールが矛盾した場合は、リポジトリ側を優先します。

## 7. 進め方

| 段階 | 内容 | 完了条件 |
|---|---|---|
| 1 | テスト用Spring Bootリポジトリに、設定ファイル、`architecture/`、ArchUnitテストを用意する | 設定した各コマンドが単独で成功する |
| 2 | プラグインにG0、G2、G3と、対応するエージェントを実装する | 小さなAPIを1本、設計から実装まで通せる |
| 3 | レイヤ構造が異なる2つ目のリポジトリで試す | **プラグインを変更せずに動く** |
| 4 | G1、G4、hookを追加する | 設計からレビューまで通せる |

段階3で、共通部分と固有部分を正しく分けられているかを確認します。

テスト用のSpring Bootプロジェクトは、このリポジトリとは別のリポジトリで管理します。

## 8. 未決事項

| 項目 | 決める時期 |
|---|---|
| テスト用リポジトリのビルドツール、レイヤ構造、モジュール構成 | 段階1 |
| カバレッジの閾値と、計測対象から除外するクラス | 段階1 |
| Checkstyle、ArchUnit、設定ファイルを緩めてゲートを通す変更の検出方法 | 段階2 |
| G1での人の承認の記録方法 | 段階4 |
| 探索的テストを任意の工程として加えるか | 段階4の後 |
| hookで終了を止めない条件（承認待ち、リトライ上限での停止など） | 段階4 |

レイヤ構造が2〜3種類に集約できると分かった場合は、プラグイン側に構造の型を用意し、各リポジトリで選ぶ方式を検討します。
