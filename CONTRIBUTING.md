# 贡献指南 / Contributing to WishingSkin

感谢你关注并参与 WishingSkin！无论是报告问题、改进文档、完善界面体验，还是提交后端与扩展功能，都欢迎通过 Issue 或 Pull Request 与我们协作。

## 仓库分工

- [WishingSkin/WishingSkin](https://github.com/WishingSkin/WishingSkin)：宿主服务端、Vue 前端工作台、皮肤站核心 API、Yggdrasil、备份迁移工具与系统手册。
- [WishingSkin/plugins](https://github.com/WishingSkin/plugins)：官方 Plugin Runtime v2 动态插件、打包验签工具 `tools/pack` 以及静态市场索引 `catalog.json`。

## 开发环境要求

- **Go**：`1.26.11`（见 `go.mod`）
- **Node.js / pnpm**：Node.js `24.19.0`、pnpm `11.24.0`
- **数据库（运行集成测试时可选其一或双库）**：PostgreSQL 与 MySQL 8

更多本地调试与界面视觉规范请参考 [开发指南](docs/development-guide.md) 与 [集成测试说明](docs/integration-testing.md)。

## 本地构建与验证流程

> [!IMPORTANT]
> 前端构建（`pnpm --dir web build`）会先删除旧的哈希资源再输出至嵌入式目录，因此必须**串行执行**前端构建与 `go build` / `go test` / `go vet`，避免 Go `embed` 读取到清理中的中间状态。

```bash
# 1. 前端依赖、单元测试与生产构建
pnpm --dir web install --frozen-lockfile
pnpm --dir web test
pnpm --dir web build

# 2. Go 静态检查与无库单元测试
go vet ./...
go test ./...
```

如需运行完整 MySQL 8 与 PostgreSQL 双库集成测试，请设置对应测试 DSN 后再执行 `go test ./...`。

## 提交与 Pull Request 规范

1. **保持改动聚焦**：一次 PR 只解决一个明确问题或功能点，避免顺手重构无关代码或调整未涉及文件的排版。
2. **契约与兼容性**：修改配置项、数据库迁移、API 字段或 Yggdrasil 响应时，须同步检查离线备份恢复（`internal/backup`）并更新对应文档。
3. **验证透明**：在 PR 描述中如实填写已运行的测试命令、数据库环境与验证范围；涉及前端界面或样式调整时，建议附上桌面端与移动端截图。
4. **文档与界面文案**：使用清晰直接的中文表达，不随意新增依赖或过度抽象；英文映射文件见 `web/src/i18n.en.ts`。

## 反馈渠道

- **Bug 报告 / 功能建议**：使用 [Issue 表单](https://github.com/WishingSkin/WishingSkin/issues/new/choose) 提交结构化信息。
- **部署与使用答疑**：前往 [GitHub Discussions](https://github.com/WishingSkin/WishingSkin/discussions)。
- **安全漏洞**：请勿在公开 Issue 或 PR 中披露，务必通过 [GitHub Private Vulnerability Reporting](https://github.com/WishingSkin/WishingSkin/security/advisories/new) 私密报告，详见 [SECURITY.md](SECURITY.md)。

## 贡献者授权声明（轻量“提交即同意”）

> 以下中文说明便于快速阅读；如存在歧义，以下方英文条款为准。

### English — Contributor License Grant

By submitting a pull request, patch, documentation update, or other contribution ("Contribution") to this repository, You represent and agree that:

1. **Right to Submit**: You have the legal right and authority to submit the Contribution (either as the original author or with explicit permission from the rights holder / your employer). Your Contribution does not knowingly infringe third-party intellectual property rights or introduce incompatible third-party licenses.
2. **Project License Grant**: Your Contribution is submitted under the terms of this repository's current license (`KSAL-SA-1.0`).
3. **Maintainer Dual-Licensing & Relicensing Grant**: You grant the project maintainer, **Kyan (Kyanetwork)**, a perpetual, worldwide, non-exclusive, no-charge, royalty-free, irrevocable, sublicensable copyright and patent license to reproduce, prepare derivative works of, publicly display, publicly perform, sublicense, and distribute Your Contribution (and derivative works) under:
   - the repository's current license (`KSAL-SA-1.0`),
   - any future license version adopted by the maintainer for future releases of the project (including OSI-approved open-source licenses or Kyanetwork License Suite updates), and
   - separate commercial license agreements offered by the maintainer.
4. **Retention of Your Rights**: You retain full ownership and copyright of Your own Contribution and remain free to use it elsewhere as you wish.
5. **No Obligation to Merge**: Submitting a Contribution does not obligate the maintainer to accept or merge it.
6. **AI-Generated or Third-Party Snippets**: If a substantial portion of Your Contribution comes from third-party code or generated snippets with unclear provenance, please disclose that clearly in the PR description.

If you are submitting on behalf of an employer or have questions about these terms, please contact **service@kyanet.work** before opening the PR.

### 中文说明

向本仓库提交 Pull Request、补丁、文档更新或其他贡献时，即表示你承诺拥有提交权限、同意按当前根目录 `LICENSE`（`KSAL-SA-1.0`）发布，并授予维护者 **清安（`Kyan / Kyanetwork`）** 永久、全球、非独占、免费、不可撤销且可转授权的许可，用于当前版本、未来新版本协议调整及独立商业双授权。你仍完整保留自身贡献的著作权。如有雇主授权或条款疑问，请在提 PR 前联系 **service@kyanet.work**。
