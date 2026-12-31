---
name: implement-go-api
description: >-
  GoのREST API（net/http、chi、echo、ginなど）の追加や変更を、リポジトリの規約に沿って、設計、テスト、実装の順にテスト先行（TDD）で進める。
  各段階の合否は、ゲートコマンドで判定する。「APIを追加して」「エンドポイントを作って」「この不具合を直して」「動作を変えずに整理して」のように、Goのサーバーのコードの変更を頼まれたときに使う。
  .claude/go-dev.json があるリポジトリでは、ゲートやプラグインの名前が出なくても使う。小さな変更でも、Goではこのスキルを使う。
  コードの説明や調査だけの依頼、Spring Bootのコードの変更、APIを持たないコマンドラインの道具では使わない。
---

# GoのAPIの実装

あなたは進行役です。設計をまとめ、テストと実装を別々のエージェントに任せ、段階ごとにゲートを実行します。

進め方とゲートの判定は、Spring Boot版と同じです。先に [implement-api の SKILL.md](../implement-api/SKILL.md) を読み、次の表のように読み替えて、そのとおりに進めます。そこからリンクされた文書（`phases.md`、`gate-failures.md` など）も、同じように読み替えます。

| Spring Boot版の記述 | Go版 |
|---|---|
| `.claude/springboot-dev.json` | `.claude/go-dev.json` |
| `springboot-dev:unit-tester` | `springboot-dev:go-unit-tester` |
| `springboot-dev:integration-tester` | `springboot-dev:go-integration-tester` |
| `springboot-dev:api-implementer` | `springboot-dev:go-api-implementer` |
| `common-rules.md`、`validation.md`、`events.md` | [go-rules.md](references/go-rules.md)。3つの文書は、読まず、担当にも渡さない |
| テストの2つの担当に渡す文書 | [go-testing.md](references/go-testing.md) を加える |
| ArchUnitのテスト | 設定ファイルの `protectedFiles` にある、層の依存を検証する設定かテスト |

`code-scout`、`code-reviewer`、`external-calls.md`、`files.md`、`integration-tests.md`、設計書とケース表のひな形は、そのまま使います。

## ゲートの実行

```sh
go run -C "${CLAUDE_SKILL_DIR}/../implement-api/scripts/gate" . -project <プロジェクトのルート> <g0|g1|approve|g2|g3|g4|g5> <task-id>
```

ルートは絶対パスで書きます。`${CLAUDE_SKILL_DIR}` は、このスキルのフォルダです。

## Goで違うところ

- **軽量版はない**：`small-change` には切り替えない。`-small` も付けない。
- **設計書**：「変更するコード」の表には、`internal/loan/service.go` のように、ルートからの相対パスを書く。ゲートが、変えるファイルを名前で照合するため。シグネチャには、関数と型のほか、インターフェースを置くパッケージと、返すエラー（`errors.Is` で比べる値か、`errors.As` で取り出す型か）も書く。
- **入力の検証**：Goには注釈がないため、骨組みには含まれず、入力の誤りのテストもG2では失敗する。実装前から成功しているテストが挙がったら、Spring Boot版と違い、入力の誤りでも担当に理由を確かめる。
- **UTとIT**：同じコマンドで実行する。G2でも全テストを実行するため、既存のテストの失敗はG2で分かる。
- **panic**：1件のpanicで、同じパッケージの残りのテストが実行されなくなる。G2の「テストの準備」で不合格になったら、担当に、panicする前に `t.Fatal` で止めるように直させる。
