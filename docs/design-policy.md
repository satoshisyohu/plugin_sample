# springboot-dev プラグイン 設計方針

Spring BootのREST APIプロジェクトで、設計・実装・単体テスト（UT）・レビューを進めるClaude Codeプラグインの設計方針です。

- 状態：方針合意済み、実装前
- 最終更新：2026-12-27

## 1. 目的と前提

各リポジトリの実装規約とアーキテクチャに沿って、APIの設計からUT、レビューまでを一貫した手順で進められるようにします。

- 対象は複数のSpring Bootリポジトリで、**レイヤ構造はリポジトリごとに異なる**
- 進行役のskillが、フェーズごとに専用のエージェントへ作業を任せる（オーケストレーション方式）
- フェーズの合否は**決定論的なゲート**で決める。スクリプトの終了コードで判定し、エージェントの「完了しました」という報告は判定に使わない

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
│   │   └── common-rules.md        # 全リポジトリ共通のルール
│   ├── assets/
│   │   ├── design.template.md     # 設計書のひな形
│   │   ├── architecture-index.template.md
│   │   ├── config.schema.json     # 設定ファイルの形式
│   │   └── review.schema.json     # レビュー結果の形式
│   ├── scripts/
│   │   ├── run-gate.sh            # ゲート実行の唯一の入口
│   │   └── gates/
│   │       ├── g0-preflight.sh
│   │       ├── g1-design.sh
│   │       ├── g2-implement.sh
│   │       ├── g3-unit-test.sh
│   │       └── g4-review.sh
│   └── evals/                     # skill自体のテスト
├── agents/
│   ├── api-designer.md
│   ├── api-implementer.md
│   ├── unit-tester.md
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
  "coverage": { "line": 80 }
}
```

値は記入例です。正式な項目は`config.schema.json`の作成時に確定します。

## 5. フェーズとゲート

| ゲート | 担当 | 判定内容 | 失敗時 |
|---|---|---|---|
| G0 事前チェック | スクリプト | 設定ファイル、参照先のルール、ArchUnitテストがある | 停止し、不足を人に伝える |
| G1 設計 | `api-designer` | 設計書の必須項目が埋まっている、記載したルールIDが実在する、人が承認した | 設計に戻す |
| G2 実装 | `api-implementer` | コンパイル、静的解析、ArchUnitが成功する | 実装に戻す |
| G3 UT | `unit-tester` | 全テストが成功する、カバレッジが閾値以上、`@Disabled`の追加がない | UTまたは実装に戻す |
| G4 レビュー | `code-reviewer` | `review.json`が形式どおりで、重大な指摘が0件 | 指摘の対象フェーズに戻す |

- `state.json`を更新するのは`run-gate.sh`だけとする。
- 同じゲートで3回失敗したら停止し、人に判断を求める。
- G0は、ルールがない状態でLLMが一般的な構成を推測して実装するのを防ぐために設ける。
- G4の指摘はLLMが出すため、決定論的に判定できるのは形式と件数だけである。機械で検証できるルールはG2とG3に寄せ、G4では設計意図や責務の分け方など、機械で判定できないものを見る。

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
| ControllerからRepositoryを直接呼ばない | ArchUnit | G2 |
| `@Transactional`はService層だけに付ける | ArchUnit | G2 |
| URLは複数形のケバブケースにする | OpenAPI定義の検査 | G1 |
| 責務の分け方が妥当である | 人の承認、レビュー | G1、G4 |

### 6.3 優先順位

`common-rules.md`とリポジトリ側のルールが矛盾した場合は、リポジトリ側を優先します。

## 7. 進め方

| 段階 | 内容 | 完了条件 |
|---|---|---|
| 1 | テスト用Spring Bootリポジトリに、設定ファイル、`architecture/`、ArchUnitテストを用意する | 設定した各コマンドが単独で成功する |
| 2 | プラグインにG0、G2、G3と、対応するエージェントを実装する | 小さなAPIを1本、実装からUTまで通せる |
| 3 | レイヤ構造が異なる2つ目のリポジトリで試す | **プラグインを変更せずに動く** |
| 4 | G1、G4、hookを追加する | 設計からレビューまで通せる |

段階3で、共通部分と固有部分を正しく分けられているかを確認します。

テスト用のSpring Bootプロジェクトは、このリポジトリとは別のリポジトリで管理します。

## 8. 未決事項

| 項目 | 決める時期 |
|---|---|
| テスト用リポジトリのビルドツール、レイヤ構造、モジュール構成 | 段階1 |
| カバレッジの閾値と、計測対象から除外するクラス | 段階1 |
| `@Disabled`の追加を検出する際の比較元（ブランチやコミット） | 段階2 |
| Checkstyle、ArchUnit、設定ファイルを緩めてゲートを通す変更の検出方法 | 段階2 |
| G1での人の承認の記録方法 | 段階4 |
| hookで終了を止めない条件（承認待ち、リトライ上限での停止など） | 段階4 |

レイヤ構造が2〜3種類に集約できると分かった場合は、プラグイン側に構造の型を用意し、各リポジトリで選ぶ方式を検討します。
