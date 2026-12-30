# springboot-dev

Spring BootのREST APIを、リポジトリの規約に沿って、設計、テスト（単体と結合）、実装、レビューの順に進めるClaude Codeのプラグインです。各段階の合否は、AIの報告ではなく、Goで書いたゲートコマンドが判定します。

- 全体の流れ：[進め方とゲートの図](https://satoshisyohu.github.io/plugin_sample/gates.html)
- 設計の考え方と、設定の詳細：[設計方針](docs/design-policy.md)

層の構成はリポジトリごとに違ってかまいません。規約とコマンドは各リポジトリに置き、設定ファイルでプラグインに伝えます。

## 必要なもの

| 対象 | 必要なもの |
|---|---|
| 手元の環境 | Claude Code、git、Go 1.22以降 |
| Spring Bootのリポジトリ | ArchUnitを使ったテスト、静的解析（Checkstyleなど）、JaCoCoのXMLのレポート、JUnit形式のテスト結果（Gradleでは既定で出力される） |

## 導入

### 1. プラグインを入れる

```sh
claude plugin marketplace add satoshisyohu/plugin_sample
claude plugin install springboot-dev@plugin-sample
```

更新するときは、次のコマンドを実行し、Claude Codeを起動し直します。

```sh
claude plugin marketplace update plugin-sample
claude plugin update springboot-dev@plugin-sample
```

### 2. 規約を用意する

アーキテクチャ、設計、実装、テストの規約を、リポジトリの文書として用意します。目次と詳細の分け方や、ルールへのIDの付け方は、設計方針の「[ルールの書き方](docs/design-policy.md#6-ルールの書き方)」にあります。全リポジトリに共通するルールは[プラグインの側](skills/implement-api/references/common-rules.md)にあるため、リポジトリに固有のものだけを書きます。

### 3. 設定ファイルを書く

`.claude/springboot-dev.json` を作り、gitで共有します。

```json
{
  "rules": {
    "design": ["docs/architecture/index.md", "docs/design-rules.md"],
    "implement": ["docs/architecture/index.md", "docs/coding-rules.md"],
    "unitTest": ["docs/testing-rules.md"]
  },
  "commands": {
    "compile": "./gradlew compileJava compileTestJava",
    "lint": "./gradlew checkstyleMain",
    "architecture": "./gradlew test --tests '*ArchitectureTest'",
    "unitTest": "./gradlew test jacocoTestReport"
  },
  "protectedFiles": ["config/checkstyle/**"],
  "testResults": "build/test-results/test",
  "coverage": { "line": 80, "report": "build/reports/jacoco/test/jacocoTestReport.xml" },
  "mergeRequest": { "target": "origin/main" }
}
```

結合テストの場所やコマンドが単体テストと分かれている場合、G2で変更したテストだけを実行したい場合、自動生成コードがある場合の項目は、設計方針の「[設定ファイル](docs/design-policy.md#4-設定ファイル)」にあります。

### 4. 作業の記録をgitの対象から外す

`.gitignore` に `.work/` を加えます。`.claude/` を除外しているリポジトリでは、設定ファイルが共有されるように、次の形に変えます。`.claude/` のままでは、中のファイルだけを対象に戻せません。

```gitignore
.claude/*
!.claude/springboot-dev.json
```

## 使い方

Claude Codeで、作りたいものを伝えます。

```text
申込みを取得するAPIを追加して
```

新しいAPIの追加のような変更は通常版（`implement-api`）、既存のAPIに項目を足すような小さな変更は軽量版（`small-change`）で進みます。軽量版は、設計書とレビューの観点を減らし、テストと実装を1つの会話で行います。どちらにするかは依頼の内容から選ばれ、`/springboot-dev:small-change` のように指定もできます。小さいと思って始めた変更が大きくなった場合は、途中で通常版に切り替わります。

設計がまとまると、承認を求められます。承認するまで、テストと実装には進みません。軽量版では、設定ファイルに `"smallChangeApproval": "after"` を加えると、承認を待たずにレビューまで進み、設計と結果をまとめて報告します。設定や規約に不足があれば、最初のゲート（G0）が知らせて止まります。

実装の後は、別の担当がレビューします。重大な指摘があると止まりますが、理由を伝えれば、直さずに先へ進めます。

コミット、push、PRの作成は、頼んだときだけ行います。

## このリポジトリを変更する場合

- コミットメッセージは、[Conventional Commits](skills/implement-api/references/commits.md)の形式で、日本語で書く。
- ゲート、hook、担当の役割を変えるときは、図（`docs/gates.html`）も直す。
- PRを出す前に、次の確認を行う。

```sh
(cd skills/implement-api/scripts/gate && gofmt -l . && go vet . && go test -count=1 .)
claude plugin validate .
```

`-count=1` を省かない。文書を読むテストがあり、文書だけを変えた場合は、前回の結果が使い回されるため。
