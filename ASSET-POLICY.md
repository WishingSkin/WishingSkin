# Asset & Brand Policy / 资产分权与品牌保护政策

## English Policy (Controlling)

This repository separates **software source code** from **brand identity materials** and **designated non-code / core assets**. Unless a subdirectory contains its own `LICENSE` file or a file header specifies otherwise, permissions are governed strictly by the matrix below.

### 1. Asset Licensing Matrix

| Category | Repository Paths | License / Status | Commercial Reuse |
| :--- | :--- | :--- | :--- |
| **Software Source Code** | `cmd/`, `internal/`, `pkg/`, `web/src/`, `deploy/`, build scripts | Root `LICENSE` (`KSAL-SA-1.0`) | Governed by root `LICENSE` |
| **Brand & Identity Assets** | `docs/assets/logo.svg`, `docs/assets/logo.png`, `web/public/favicon.svg`, the "WishingSkin" name and Star-Cube mark | **All Rights Reserved** | Written permission required |
| **Core Visual / Media Assets** | `web/public/backgrounds/*.webp` (original biome dual-act wallpapers) | **All Rights Reserved** | Written permission required |
| **Public Documentation & Guides** | `docs/*.md`, `README.md`, `CHANGELOG.md` | **CC BY-NC-SA 4.0** | Per CC BY-NC-SA 4.0 |
| **Examples & Synthetic Test Fixtures** | `examples/`, `testdata/` | Root `LICENSE` (`KSAL-SA-1.0`) | Governed by root `LICENSE` |
| **Third-Party Dependencies, Icons & Fonts** | See `THIRD_PARTY_NOTICES.md` | Original upstream licenses | Per upstream licenses |

> **AI Training / Automated Scraping Notice**: Where assets are marked **All Rights Reserved**, **CC BY-NC-SA 4.0**, or **KSAL-SA-1.0**, Kyan (Kyanetwork) does **not** grant permission for bulk scraping, dataset inclusion, or commercial AI model training/fine-tuning on those assets without prior written consent. *(Note: Enforceability varies by jurisdiction and platform terms; this notice states the licensor's explicit reservation of rights.)*

### 2. Brand & Fork Rules (Moderate Policy)

- **Standard Platform Forks Allowed**: You may fork this repository on platforms such as GitHub, GitLab, or Gitee for evaluation, learning, backup, submitting pull requests, or non-commercial development.
- **Public Releases / Deployments Must Rebrand**: If you publicly distribute modified builds, publish packages or container images, or deploy a modified version as an external service:
  1. Choose a **distinct project name** that cannot be confused with the official release;
  2. **Remove or replace** official logos, icons, and distinctive brand visuals listed above;
  3. Limit mentions of the original project strictly to factual origin attribution (e.g., `"Based on WishingSkin by Kyan (Kyanetwork)"`).
- **No False Endorsement**: You may not imply that your fork, product, or service is officially affiliated with, sponsored by, or endorsed by `Kyan (Kyanetwork)` or `WishingSkin`.

### 3. Permissions & Exceptions

To request permission to use brand assets or core visual assets:  
Email: **service@kyanet.work** (Subject: `Asset/Brand License Request — WishingSkin`)

---

## 中文政策说明（辅助阅读）

> 以下中文说明仅供参考；如与上方英文条款存在差异，以上方英文版本为准。

本仓库将**软件源代码**与**品牌视觉、核心非代码资产**分开授权。除非某子目录自带独立的 `LICENSE` 文件或文件头另有标注，否则各项内容按以下矩阵管理：

### 1. 资产分权矩阵

| 资产类别 | 仓库路径 | 默认授权状态 | 商业复用 |
| :--- | :--- | :--- | :--- |
| **软件源代码** | `cmd/`、`internal/`、`pkg/`、`web/src/`、`deploy/`、构建脚本 | 遵循根目录 `LICENSE`（`KSAL-SA-1.0`） | 依根目录 `LICENSE` |
| **品牌与识别资产** | `docs/assets/logo.svg`、`docs/assets/logo.png`、`web/public/favicon.svg`、“WishingSkin” 名称与星芒立方标识 | **保留所有权利（All Rights Reserved）** | 须书面授权 |
| **核心视觉 / 媒体素材** | `web/public/backgrounds/*.webp`（原创双幕群系壁纸） | **保留所有权利（All Rights Reserved）** | 须书面授权 |
| **公开文档与手册** | `docs/*.md`、`README.md`、`CHANGELOG.md` | **CC BY-NC-SA 4.0** | 依 CC BY-NC-SA 4.0 |
| **示例与合成测试夹具** | `examples/`、`testdata/` | 遵循根目录 `LICENSE`（`KSAL-SA-1.0`） | 依根目录 `LICENSE` |
| **第三方依赖、图标与字体** | 详见 `THIRD_PARTY_NOTICES.md` | 各上游原协议 | 依各上游协议 |

> **AI 训练与批量抓取意愿声明**：对于标注为保留所有权利、`CC BY-NC-SA 4.0` 或 `KSAL-SA-1.0` 的内容与资产，作者清安（`Kyan / Kyanetwork`）**未授予**将其用于批量抓取、构建数据集或商业 AI 模型训练/微调的许可。（不同司法辖区对该类声明的执行力度存在差异，本条用于明确版权人保留权利的意愿。）

### 2. 品牌与 Fork 规则（温和版）

- **允许正常平台 Fork**：你可以在 GitHub / GitLab / Gitee 等平台正常 Fork 本仓库，用于学习、评估、备份、提 PR 或非商业开发。
- **公开发布 / 对外上线须更名换标**：若你公开发布修改后的成品、二进制包、镜像，或部署为面向外部用户的服务：
  1. 必须使用明显区分的**新名称**，避免用户误认为是官方版本；
  2. 必须**移除或替换**官方 Logo、应用图标与上述品牌视觉素材；
  3. 仅允许事实性来源声明（例如：`Based on WishingSkin by Kyan (Kyanetwork)` / “基于清安（Kyanetwork）的 WishingSkin 修改”）。
- **禁止冒充官方背书**：不得暗示你的修改版、产品或服务由 `Kyan (Kyanetwork)` 官方出品、赞助或背书。

### 3. 授权申请

如需申请品牌名称、Logo 或核心视觉素材的使用权，请联系：**service@kyanet.work**（邮件标题：`Asset/Brand License Request — WishingSkin`）。
