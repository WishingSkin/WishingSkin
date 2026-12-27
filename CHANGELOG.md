# 更新日志

本文件记录 WishingSkin 各版本的主要变更。版本号遵循 [Semantic Versioning 2.0.0](https://semver.org/)，详见[开发指南](docs/development-guide.md)。

## [0.5.0] - 2026-12-26

### 新增

- **声明式主题包、插件主题贡献点与布局预设**：支持管理后台导入/导出严格校验的 `.wstheme.zip` 主题包（禁止任意 CSS/JS/SVG 注入，PNG/JPEG 服务端重编码并按 `ASSET-POLICY.md` 排除官方内置壁纸）；Plugin Runtime v2 新增 `themes` 权限与贡献点（最多 8 个、校验内置 ID 冲突与官方命名空间）；首页与个性化设置新增 `layoutPreset`（`default` / `mc_official_portal` / `gallery_first`）。
- **Mojang 正版皮肤/披风一键导入**：新增 `GET /api/mojang/lookup` 与 `POST /api/mojang/import`（严格限定 `textures.minecraft.net/texture/` 白名单、SSRF 防护与 20 次/分钟限流），前端提供角色导入弹窗。
- **角色穿搭套装（Outfits）**：新增 `character_outfits`（支持皮肤 + 手臂模型 + 披风组合保存与事务化一键穿戴），提供 `GET/POST /api/outfits`、`PATCH/DELETE /api/outfits/{id}`、`POST /api/outfits/{id}/apply` 及对应前端面板。
- **创作者公开主页与精选合集**：新增公开非 PII 创作者主页（`/creators/{id}`、`GET /api/creators/{id}`）及精选合集（`/collections`、`/collections/{slug}`、公开库 `?collection=` 筛选与管理后台增删改查）。
- **管理后台趋势面板与批量运营工具**：新增 7 / 14 / 30 天站点趋势统计（`GET /api/admin/trends`）、材质批量审核（`POST /api/admin/review/bulk`）、用户筛选（角色/状态/正版绑定/角色名）以及批量调整积分/发送通知（`POST /api/admin/users/bulk`）。
- **繁体中文（`zh-TW`）完整本地化**：新增完整 `web/src/i18n.zh-TW.ts`（2,346 个唯一词条），前后端语言偏好与菜单均已支持 `zh-TW`。
- **合规审计 JSON 导出（含 SHA-256 校验）**：`GET /api/admin/events` 与导出接口支持按时间、操作、目标类型与操作人筛选，并新增 `?format=json` 规范化 SHA-256 完整性哈希导出。
- **自定义邀请码与活动积分码**：除随机生成外，支持管理员创建 4–32 位 ASCII 自定义邀请码与积分码（字母、数字、连字符或下划线，且以字母或数字开头）；新增近期邀请码列表与单条停用接口（`invitation.revoke`）。
- **动态插件卸载配置选择**：卸载通过安装加入的动态插件时，支持选择保留或同时清除插件配置、API 密钥、键值数据与关联 Webhook（`?keepConfig=true|false`），管理后台插件卡片新增快捷「打开工具页」入口。
- **角色多版本头颅 `/give` 指令与合集运营增强**：角色管理页新增快速获取玩家头颅 `/give` 指令面板（支持 `1.20.5+`、`1.16–1.20.4`、`1.13–1.15.2`、`1.8–1.12.2` 及按角色名/按贴图地址两种模式）；精选合集支持公开库可视化搜索添加、封面设置、公开库详情管理员快速加入合集及首页 `featured_collections` 橱窗；管理后台用户管理与审计记录支持筛选参数与 URL 查询同步。
- **Host API 原子签到接口**：新增 `host.points.checkin` 权限与 `POST /v1/users/{id}/points/checkin`，与网页端共用 `performDailyCheckinTx` 保证北京时间同日防重锁。

### 修复与改进

- **前端界面可读性与交互打磨**：为实景壁纸与自定义场景图加强次级文字对比度，同时在实时预览与已保存状态间严格按已配置的半透明/毛玻璃不透明度（`35%–98%`）与模糊度（`4–36 px`）渲染（移除壁纸下不透明度硬钳制并修复保存/离开时预览值误复位）；修正像素字体伪粗体与发虚渲染；显式声明浅深 `color-scheme` 并统一全局原生表单控件与焦点样式；顶栏收敛至 `64px` 并将「公开库 / 精选合集」分组至品牌左侧导航、工作台最大宽度收敛至 `1440px`；完善弹窗与提示层级（`MojangImportDialog` 存储配额错误码与自动穿戴状态提示、材质详情跳往角色管理自动关闭弹窗）及无障碍细节。
- **安全性与双库兼容加固**：完成发版前全量审查整改，包括创作者公开主页查询兼容 MySQL 8 与 PostgreSQL 双库统计、CSRF/Origin/SSRF 与输入校验加固，以及多语言词条与审计标签一致性修正。

### 伴随插件更新（[WishingSkin/plugins](https://github.com/WishingSkin/plugins)）

- 新增官方插件 `wishingskin.bot-bridge`（`0.1.0`）：面向 QQ（OneBot v11）/ Discord / KOOK 群聊机器人的账号绑定（10 分钟一次性绑定码）、解绑二次确认、群聊每日签到（调用 `host.points.checkin`）、积分/角色立绘查询（复用 `render-card` `/body` 与 `/avatar` 并脱敏内部错误）及站内事件推送，配套独立 AstrBot 插件 `astrbot_plugin_wishing_skin`（`v0.1.1`）。
- 新增共享适配库 `shared/airelay`（复用池化 SSRF 防护传输层、密钥脱敏、推理强度预设、模型列表拉取及 HTTP 400/422 降级重试工具）。
- `wishingskin.cape-studio`（`0.2.0`）：对齐 Minecraft 1.21+ Wiki 精确 42 种 `20×40` 旗帜图案、32/10 分类与织布机可视纹样/染料选择器，支持双向 `/give` 与分享链接解析导出、官方 Mojang `64×32` 鞘翅 UV 轮廓与 2D 双翼预览，默认采用黑色配色。
- `wishingskin.ai-skin`（`0.1.0-beta.4`）：接入 `shared/airelay`，新增快捷模型预设档位（`fast_low` / `balanced_medium` / `quality_high`）以及站点月度预算与用户月度上限控制。
- `wishingskin.skin-editor`（`0.2.1`）：接入 `shared/airelay`，新增双引擎局部重绘（`structured_llm` 像素网格 + `image_api` 图像重绘）、统一模型拉取与连通测试路由、常驻框选区域高亮框、可选推理强度与 HTTP 400/422 自动降级重试。
- `tools/pack` 新增 `themes` 贡献点与 `host.points.checkin` 权限校验及 `.wstheme.zip` 打包支持。

### 兼容性

- 数据库由 Schema 31 升级至 Schema 32（新增 `users.created_at` 及 `character_outfits`、`texture_collections`、`texture_collection_items`、`custom_theme_packs`、`custom_theme_pack_assets` 五张表与对应索引）；完整离线备份同步纳入 `users.created_at` 与上述新表。

## [0.4.2] - 2026-12-25

### 新增

- 积分系统新增「新用户初始积分（`initialPoints`）」配置（默认 `0`）：启用积分系统且大于 `0` 时，新用户完成注册入站即自动发放初始积分并写入流水，解决开启积分扣费后新玩家无法创建角色或上传皮肤的问题。

### 修复与改进

- 修复开放注册验证逻辑错误强绑定 Cloudflare Turnstile 的问题：邮箱验证模式仅要求配置可用 SMTP 邮件服务，Turnstile 降级为所有开放注册模式的可选防护开关，未配置 Turnstile 时前后端不再阻断注册或强行展示验证提示。

### 授权协议变更

- 项目源码自 `v0.4.2` 起由 MIT 切换为 `KSAL-SA-1.0`（强回馈源码可用协议，详见 `LICENSE`、`NOTICE`、`ASSET-POLICY.md` 与 `COMMERCIAL.md`；`v0.1.0`–`v0.4.1` 历史版本维持原 MIT 授权不可撤销）；同步在发行归档与 Docker 镜像中打包 `LICENSE` 与 `NOTICE`。

### 伴随插件更新（[WishingSkin/plugins](https://github.com/WishingSkin/plugins)）

- `wishingskin.ai-skin`（`0.1.0-beta.3`）：针对中转站对上游 HTTP `400 / 422` 脱敏返回中文通用错误（如 `gpt-6.3-astra`）新增跨协议阶梯参数降级与自动流式回退；新增可选「文本模型推理强度（`llm_reasoning_effort`，默认 `auto` 不传，支持 `none` / `minimal` / `low` / `medium` / `high` 及 BYOK 面板设置，遇上游拒绝自动剥离重试）」；将默认单次任务超时提升至 `180` 秒（范围 `15–300` 秒，BYOK 连通测试提升至 `45` 秒），以适配长思考推理模型。

### 兼容性

- 数据库维持 Schema 31，无新增表结构迁移，可从 `v0.4.0` / `v0.4.1` 原地平滑升级。

## [0.4.1] - 2026-12-16

### 修复

- 修复 PostgreSQL 环境下使用 Passkey 无密码登录及 2FA 验证时，因 `LEFT JOIN account_states ... FOR UPDATE` 触发数据库报错导致返回 HTTP 503 的问题（改为锁定 `user_passkeys` 与 `users` 行后独立读取 `account_states`）。
- 修复 `GET /api/site` 合并设置查询时误用 `"theme_font"` 键名而非 `store.ThemeFontSetting`（`"theme_custom_font"`），导致前端无法读取已导入自定义字体元数据的问题。
- 修复双库集成测试中 `TestEmailChangeWorkflowBothDatabases` 漏传注册模式与 `TestSchema29ResumesBothDatabases` 硬编码旧版本号的校验问题，并同步 `README.md` 官方插件版本表。

### 兼容性

- 数据库维持 Schema 31，无新增表结构迁移，可从 `v0.4.0` 原地平滑升级（同样兼容从更早版本直接按升级手册正向迁移）。

## [0.4.0] - 2026-12-16

### 新增

- 新增可选 Passkey（WebAuthn）无密码登录与两步验证方式（Schema 31：`user_passkeys`、`user_security_preferences`、`auth_challenges` 表）：纯零依赖实现 ES256 / RS256 / EdDSA 凭证校验与硬件安全密钥/系统生物识别注册管理；新注册用户首次登录展示可选的安全加固引导横幅，并在「账号 → 个人资料与安全」提供两步验证总开关（关闭需输入当前密码或已完成 2FA 校验）及默认首选第二因子设置（`totp` / `passkey`）。
- 新增设备与游戏会话管理（Schema 31 扩展 `web_sessions` / `game_tokens` 元数据列）：用户可查看活跃网页会话与启动器 Yggdrasil 游戏令牌的摘要 UA、IP、登录方式与最近使用时间，支持踢出单个其他网页会话、一键登出其余全部网页端以及吊销指定或全部启动器令牌。
- 升级两阶段更换绑定邮箱与全链路安全告警（Schema 31 扩展 `email_change_requests`）：换绑时须先通过原绑定邮箱 6 位验证码校验身份（原邮箱不可用时支持通过已启用的 TOTP 或 Passkey 替代校验），再向新邮箱发送 30 分钟确认链接；当触发换绑邮箱、自助修改/重置密码或管理员修改邮箱/重置密码时，系统均会向原绑定邮箱投递独立安全告警邮件（不附带高危直链）。
- 扩展「游戏接入」服务端联机接入辅助：`GET /api/integration` 新增 `serverIntegration` 配置块，前端提供 Paper / Fabric / Velocity / BungeeCord 一键启动参数生成、`authlib-injector` 官方源与 BMCLAPI 镜像下载脚本以及可选预取 Yggdrasil 元数据 Base64（`-Dauthlibinjector.yggdrasil.prefetched`）开关。
- 新增异地 S3 备份同步与加密归档（CLI 新增 `decrypt-backup`）：支持复用已配置的对象存储或独立 S3 目标、远程按份数自动清理、`backup.completed` / `backup.failed` Webhook 通知、可选独立口令加密 `.tar.gz.wsenc`（Argon2id + 分块 AES-256-GCM）及 `.sha256` 校验文件上传，以及离线 `wishingskin decrypt-backup` 解包恢复流程。
- 邮件样式新增顶部宽幅 Banner 图片（`bannerUrl`）、Logo 置于品牌名前方的页头排版与 `更换邮箱` 模板定制；管理后台「用户管理 → 管理账号」支持直接修改用户邮箱并记录 `user.change_email` 审计事件；补充 Docker（`USER 65532:65532`）及 Linux / `systemd` 备份路径配置文档。

### 改进、修复与性能优化

- 性能与网络加固：复用全局池化 `*http.Transport` 单例（插件出站转发、Turnstile 校验等）避免高频建连与 TLS 握手开销；合并存储配置 SQL 查询并按密文摘要缓存 S3 客户端实例；将限流器过期限流清理改为按 `lastSweep` 节流并优化单键 O(1) 检查；调大插件 `route` 执行与 HTTP 写超时至 90s/95s 以匹配长耗时 AI 请求；Schema 31 为高频关联查询补充 13 个索引并消除备份列表页空闲 3 秒轮询与重复 i18n 键。
- 界面与文档完善：修复设置表单操作栏内按钮高度对齐问题；完善 `README.md`、`CONTRIBUTING.md`、Issue/PR 模板及全套公开手册的 Linux/macOS 与 Windows 双平台命令说明。

### 伴随插件更新（[WishingSkin/plugins](https://github.com/WishingSkin/plugins)）

- `wishingskin.ai-skin`：新增用户自带 API Key（BYOK）、多协议与多响应模式适配、`POST /models` 与 `POST /admin/models` 上游模型列表拉取、`64×32`/`128×64`/`256×128` 披风与鞘翅双 UV AI 生成，以及 `image_api` 2–3 版正交草案并行生成（`awaiting_selection` 状态暂不扣分，`POST /jobs/select` 选定投影后单次结算积分），并支持向 `render-card` 与 `skin-editor` 跨工具流转。
- `wishingskin.render-card`：新增 `POST /poster` 透明背景角色海报导出接口（支持正面/背面/双视图、已穿戴或草稿披风叠加、可选像素铭牌与 `draftPoster` 跨插件联动）。
- `wishingskin.skin-editor`：新增 `64×32` 披风与鞘翅画布模式、框选区域与 `POST /ai/redraw` 严格掩膜 AI 局部重绘（支持记忆级 BYOK）、画布主色聚类提色、对称中轴线与一键对侧镜像，以及实时 3D 动作（站立/待机/行走/奔跑）与外层切换。
- `wishingskin.cape-studio`（新增官方插件）：支持 Minecraft 原版 16 色染料与 40 种旗帜图案、`/give`（1.20.5+ / 旧版 NBT / 简写）解析、渐变 + 4×4 Bayer 抖动与像素徽章合成、多分辨率披风与匹配鞘翅导出及联动精修；复用共享安全 HTTP 连接池。

### 兼容性

- 数据库由 Schema 29 单向升级至 Schema 31（经 Schema 30 新增 `email_change_requests`，Schema 31 新增 `user_passkeys`、`user_security_preferences`、`auth_challenges`，扩展 `web_sessions` / `game_tokens` / `email_change_requests` 列并补充 13 个查询索引）。
- 完整备份保留 `user_passkeys` 与 `user_security_preferences`，按凭据策略排除短期 `email_change_requests` 与 `auth_challenges`。低于 Schema 31 的旧备份须先用对应旧版本恢复到独立空目标，再由 `v0.4.0` 执行 `migrate` 升级；升级前请先备份当前环境与 32 字节设置密钥。

## [0.3.0] - 2026-11-27

### 新增

- Plugin Runtime v2（`protocol: 2`）：扩展 `pkg/plugin` SDK（新增 `UserFrontend`、`HookRequest` / `HookDecision`、`RuntimeResponse` 二进制响应字段与 `ServeRuntimeV2`），管理端区分展示“官方扩展”与“官方签名”徽标。
- Ed25519 官方插件签名与内置信任公钥：在 `internal/runtimeplugin` 中内置正式官方发布公钥（`BuiltInOfficialPublicKeys()`），支持通过 `WS_OFFICIAL_PLUGIN_PUBKEYS` 追加逗号分隔公钥；仅验签通过的动态包可使用 `wishingskin.` 命名空间。
- 同步合规审核钩子（`hooks`、`hooks.image`）：支持在账号改名、角色改名及材质上传落库前触发 `text.check` 与 `texture.upload.check` 进行拦截、放行或转审。
- 内部 Host API 与扩展事件：宿主仅监听 `127.0.0.1:0` 提供按插件 Bearer Token 鉴权的受控接口（支持读取站点、角色、材质字节，并按权限写入新材质、穿戴绑定与扣减积分）；事件系统新增 `character.rename`、`character.delete`、`minecraft.link`、`minecraft.unlink`。
- 用户端工具工作区与材质动作槽位：新增 `/user/tools/{pluginId}/{frontendId}` 工具箱与材质详情动作入口，提供主题/字体令牌同步、材质选择器、本地文件导出、右侧 3D 实时预览停靠栏、跨工具一键跳转与 `wishingskin:ready` 握手。
- 官方静态插件市场接入与安全重定向下载：后台插件市场支持一键填入官方市场源（`https://wishingskin.github.io/plugins/catalog.json`）；市场目录与包下载客户端支持最多 5 跳的安全重定向，拦截私网/回环/元数据 IP 与 HTTPS 降级跳转，兼容 GitHub Releases 302 下载链路。

### 改进与修复

- 优化 `PluginFrontend` 与 `UserToolsWorkspace` 跨工具上下文传递，修复响应式 `Proxy` 引发的结构化克隆异常及下载/变更通知桥接字段兼容性。
- 修复 PostgreSQL 集成测试并发执行时查询全局 `pg_indexes` 引起的偶发 OID 竞态。

### 兼容性

- 数据库维持 Schema 29，无新增表结构迁移，可从 `v0.2.0` 原地平滑升级并完全兼容既有 `protocol: 1` 社区插件。

## [0.2.0] - 2026-11-25

### 新增

- 新增正版 Minecraft Java 账号验证与绑定插件（`wishingskin.minecraft`，默认关闭）：支持管理员加密配置 Microsoft Entra 应用凭据，用户通过 Microsoft OAuth2 + PKCE S256 → Xbox Live → XSTS → Minecraft Services 校验 Java 版持有权限后显式确认绑定（支持带密码解绑与审计，不改变已有角色 UUID）。
- 新增个人通知收件箱与可选邮件投递：提供 `/api/notifications` 游标分页、未读计数与已读接口，顶栏 `NoticeCenter` 集成未读角标、个人通知与站点公告双栏切换；审核结果、举报处置、管理员下架及用户积分/角色上限/手动邮箱验证均在事务内写入通知，支持在“邮件与验证”开启个人通知邮件（`notificationEmailEnabled`）。
- 新增 OAuth2 窄范围客户端白名单与只读 API（`wishingskin.oauth2`）：新增 `characters:read`、`textures:read`、`points:read`、`minecraft:read` 四个只读资源 Scope 与对应的 `/oauth/api/{characters,textures,points,minecraft}` Bearer 端点；管理员可限制每个应用允许申请的权限范围，授权同意页按身份与只读数据清晰分组并支持浅深自适应，用户「已授权的应用」合并展示全部有效权限。
- 新增活动积分码生成、导出与兑换（`wishingskin.points`）：支持管理员生成单次永久或自定义可用次数（1–10000）与有效时长（0–8760 小时）的活动积分码、查看最近状态与一键停用、支持 TXT/CSV 重复导出（审计日志不记录明文）；用户可在积分页输入并原子兑换（同用户单码限领一次），到账记入流水并推送个人通知（可选邮件投递）。
- 新增限时/限次邀请码模式（`wishingskin.invitations` v1.2.0）：保留默认单次、永久有效生成规则，可选自定义单码可用次数（1–1000）与有效时长（0–8760 小时）；支持按可用（未用完且未过期）或全部导出，CSV 扩展 `remaining_uses` 与 `expires_at` 列。
- 新增可配置的高清材质上传策略（`content_policy`）：管理员可在「材质管理 → 上传与审核设置」配置皮肤最大宽度（`64`/`128` 默认/`256`/`512`/`1024`）、披风最大宽度（`64–1024`）及 PNG 文件上限（`1–8 MiB`），HTTP 上传与 `import-textures` CLI 在事务内统一校验，上传要求面板同步展示。
- 新增单二进制批量材质导入 CLI 子命令（`import-textures`）：支持目录/递归扫描、`--owner` 指定所有者（UID 或邮箱）、`--kind=auto|skin|cape` 自动推断、`--dry-run` 零写入预检、单用户去重跳过（`--skip-duplicates`）、上传审核策略遵循或 `--skip-review`，复用 PNG / 尺寸 / 标签 / 配额 / S3 同步逻辑并输出结构化 JSON 报告。
- 新增 Yggdrasil 角色名 / 非邮箱登录开关（`feature.non_email_login`，`PATCH /api/admin/settings` `yggNonEmailLogin`）：启用后允许玩家在 `authlib-injector` 启动器直接填写角色名与密码登录，并自动选中对应角色；同步展示于游戏接入面板。
- 新增公开材质独立可分享详情链接（`/library/{id}`，含前端一键复制分享链接按钮、公开库 `sort=newest` 按最新上传排序及展示上传日期；首页橱窗直达对应材质详情）。
- 新增管理员单用户运营控制（`GET /api/admin/users` 返回积分、角色数与独立上限，`PATCH /api/admin/users/{id}` 与用户管理弹窗支持调整积分并写入流水与审计、设置/清除单用户独立角色上限、管理员重置用户密码并立即撤销全部网页会话与游戏令牌）。

### 改进与修复

- 交互优化与未保存保护：新增编辑与一次性密钥弹窗关闭确认并修复拖选文字误关遮罩；建立全站路由、标签页、`popstate` 返回与 `beforeunload` 离开防护（保留个性化切换草稿并标示未保存圆点，支持 `Ctrl/Cmd+S`）；新增统一复制按钮 `CopyButton`、PNG 上传拖拽与本地宽高/大小预检。
- 完善 P0 安全、状态与迁移一致性：管理员写事务加锁后复核网页会话有效性；`GET /api/site` 与 `GET /api/characters` 分离全站默认与个人角色上限；Yggdrasil 角色名登录在签发令牌事务内读取一致的角色快照；Blessing Skin 迁移导出/导入保留 `textures.upload_at -> texture_records.created_at`；前端分享详情弹窗区分 HTTP 404 与临时加载失败并提供重试。

### 数据库与兼容性

- 数据库升级至 Schema 27（为 PostgreSQL 补充 `characters(user_id)` 索引 `characters_user_id_idx`，对齐 MySQL 外键索引）。
- 数据库升级至 Schema 28（新增 `user_notifications` 个人通知收件箱表及索引、`minecraft_verifications` 正版账号绑定表、`minecraft_flows` 短期授权状态表；完整备份保留前两张业务表并排除 `minecraft_flows`）。
- 数据库升级至 Schema 29（为 `oauth_clients` 增加 `allowed_scopes` 客户端权限白名单列，并新增 `point_codes` 与 `point_code_redemptions` 活动积分码及防重领表；离线备份保留 `allowed_scopes` 并比照邀请码将活动积分码与兑换表列为凭据排除）。

## [0.1.1] - 2026-11-24

### 新增

- 新增后台“站点设置 → 存储与备份 → 存储配额”可视化配置（单账号与全站配额，MiB 为单位，`0` 表示不限，保存后热生效并覆盖环境变量默认值，同时纳入字段级审计记录）。
- 新增后台历史公告删除接口（`DELETE /api/admin/notices/{id}`）与品牌设置页历史公告管理列表，支持清理不再需要的历史公告（删除当前生效公告时同步撤下首页展示并写入审计日志）。

### 文档

- 同步修正 `README.md` 与多篇公开手册中的 Schema 25 与 `v0.1.0` 特性说明，补充 GitHub Releases 预编译发行包与 `ghcr.io/wishingskin/wishingskin` 镜像使用指引。

## [0.1.0] - 2026-11-21

WishingSkin 首个公开版本（数据库 Schema 25）。

### 核心能力

- **账号与角色管理**：邮箱密码注册/登录、邮箱验证与找回、角色多槽位与稳定 UUID、皮肤与披风独立绑定及按角色覆盖标准/纤细手臂模型；支持 TOTP 两步验证、一次性恢复码与管理员手动激活。
- **游戏外置登录与兼容接口**：完整 Yggdrasil / authlib-injector 认证与 RSA 签名接口、一键拖拽启动器接入链接、CustomSkinLoader 与传统材质直链兼容。
- **材质库与社区互动**：按内容 hash 去重存储、单账号/全站存储配额与用量进度条、公开材质库与个人衣柜、材质点赞、近期热门 / 点赞最多 / 收藏最多榜单、首页热门材质橱窗、上传审核与举报处置、增强 3D 预览（动作预设、外层饰品开关、披风/鞘翅切换、2× 立绘 PNG 导出）。
- **主题系统与界面定制**：内置默认 + 13 套主题（含 8 套 Minecraft 群系/维度地上地下双幕实景壁纸与全群系原版像素氛围粒子）、Minecraft `client.jar`/资源包 112 键贴图与粒子提取、3 套 SIL OFL 1.1 开源像素字体及自定义 WOFF2 / 外链 CSS 字体、面板实色/半透明/毛玻璃实时预览调节与用户本地主题偏好。
- **认证扩展与插件体系**：多 OIDC 提供商接入、内置 OAuth2/OIDC 授权服务（PKCE S256 + Refresh Token 轮换）、AuthMe/HTTP 外部账号连接器、S3 对象存储与短期签名 CDN、官方插件模块与支持热加载/受控前端/SQL 迁移/持久 Webhook 的动态可执行插件。
- **运维、备份与迁移**：MySQL 8 与 PostgreSQL 16 双库支持、管理后台运行概览与字段级审计日志、离线与每日定时完整备份及材质来源完整性核验、Blessing Skin 6.0.2 只读导出/预检/隔离迁移工具。
