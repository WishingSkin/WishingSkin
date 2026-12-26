# 架构与数据模型

WishingSkin 采用 Go 模块化单体后端与 Vue 3 / TypeScript / Vite 前端。构建后的前端静态资源直接嵌入 Go 二进制，由同一个 HTTP 服务统一提供网页、管理 API、材质分发与 Yggdrasil 认证接口。数据库支持 MySQL 8 与 PostgreSQL，当前 schema 版本为 32。

## 代码模块

| 目录 | 职责 |
| --- | --- |
| `cmd/wishingskin` | 命令行入口，包含服务启动、管理员初始化、迁移、批量材质导入与离线备份恢复命令 |
| `internal/httpapi` | 业务 API、网页会话、权限校验、个人通知、主题资源提取与第三方集成流程 |
| `internal/store` | 数据库连接抽象、schema 迁移与跨进程数据库锁 |
| `internal/textureimport` | PNG 材质校验、配额核算与目录批量导入引擎 |
| `internal/bsmigration` | Blessing Skin 6.0.2 只读导出、离线预检查与空目标导入 |
| `internal/backup` | 离线完整备份导出、隔离空目标恢复与加密归档打包/解包 |
| `internal/webauthn` | 零依赖 WebAuthn / Passkey CBOR 解码与 ES256 / RS256 / EdDSA 凭证校验 |
| `internal/credential` | 本站密码哈希与受支持的旧密码算法校验 |
| `pkg/plugin`、`pkg/storage` | 社区插件 SDK 与对象存储扩展接口契约 |
| `web/src` | 前端页面、组件、多语言文案、主题系统与 3D 预览 |
| `testdata` | 合成迁移夹具、外观测试图片生成器与资源检查工具 |

## 核心领域模型

### 账号与角色

- 一个账号可拥有多个角色和多条材质记录。新账号 ID 默认按独立计数器递增，可在后台切换为 10 位随机数字，已有 ID 保持不变；`users.created_at` 记录新注册账号的创建时间（用于站点趋势统计）。
- 每个角色拥有稳定 UUID，并分别绑定皮肤、披风与手臂模型；玩家可将“皮肤 + 手臂模型 + 披风”保存为命名穿搭套装（`character_outfits`）。角色改名不重算 UUID；从 BS 迁入的角色完整保留原站 UUID。账号 ID、角色 ID、角色 UUID 与材质记录 ID 彼此独立。

### 材质分层设计

材质分为逻辑记录与物理文件两层（设计背景见 [ADR 0001](adr/0001-texture-records-and-files.md)）：

- **材质记录**：保存上传者、名称、描述、类型（皮肤/披风）、默认手臂模型、公开状态、分类、标签与审核状态。
- **材质文件**：按内容 hash 去重保存 PNG 字节，多条独立记录可共享同一份物理文件。
- **衣柜与合集**：衣柜记录账号与材质记录的收藏关系及个人别名，不复制文件；精选合集由 `texture_collections` 与 `texture_collection_items` 管理专题策划与排序。自定义主题包元数据与重编码素材分别存于 `custom_theme_packs` 与 `custom_theme_pack_assets`。将皮肤应用到角色时选择的标准/纤细手臂仅作用于该角色，不修改原材质记录。

“未公开”仅隐藏公开库与公共详情，持有有效文件链接的客户端仍可加载；审核拦截、整图下架与删除遵循独立检查，且文件删除/回收前会核验共享引用，避免误伤其他记录或角色。

## 认证与插件体系

- **登录边界**：网页登录支持邮箱密码、可选 TOTP 与 Passkey（WebAuthn ES256/RS256/EdDSA）无密码登录及两步验证，登录态与启动器令牌均记录设备元数据并可逐端撤销；OIDC 按 `issuer + subject` 绑定，不按同邮箱自动合并，未绑定新身份须遵守本站注册规则。Minecraft 客户端始终使用本站密码走 Yggdrasil 认证，TOTP、Passkey 与 OIDC 不会替代游戏密码。
- **授权与外部连接**：内置 OAuth2/OIDC 授权服务支持授权码 + PKCE S256、应用 `allowed_scopes` 权限白名单、RS256 ID Token、Refresh Token 轮换、撤销、内省及窄范围 Bearer 只读资源端点（详见[授权服务](oauth-provider.md)）；AuthMe 与 HTTP 连接器仅用于主动验证并绑定外部身份，不以源站密码直接登录本站；官方 `wishingskin.minecraft` 插件将正版 Minecraft Java 验证映射独立保存在 `minecraft_verifications`，不修改站内角色 UUID。
- **积分与活动积分码**：`wishingskin.points` 将账本流水记入 `point_entries`，活动积分码密文与防重领状态分别存于 `point_codes` 与 `point_code_redemptions`；单用户对同一积分码至多兑换一次。
- **插件模型**：
  - 官方插件随主程序内置，启停与配置保存在数据库。
  - 源码插件通过 Go SDK 与主程序一同编译运行。
  - 动态可执行插件通过 ZIP 或静态市场源安装，在独立子进程中运行，支持热重载、路由、管理页面、定时任务、KV 存储、SQL 迁移与受控 iframe 前端，Webhook 与动态插件事件通过持久队列异步投递。
  - 进程分离仅做接口隔离，不构成操作系统级沙箱，插件仍按可信本机代码管理（详见[社区插件 SDK](community-plugin-sdk.md)）。

## 存储、加密与恢复边界

- **本地优先 + 远端可选**：材质默认落盘本地，S3 对象存储插件提供远端同步与异常回退；公开材质 CDN 只分发已审核的公开文件并使用短期签名 URL。上传、同步、回收、CLI 批量导入与备份通过数据库命名空间级存储锁互斥协调。上传受单账号与全站配额限制，物理文件摘要记录在 `texture_file_integrity` 中用于备份来源核验；个人通知收件箱存储在 `user_notifications`；导入的主题贴图与自定义字体拆分为独立设置行保存。
- **凭据加密**：SMTP、Turnstile、OIDC、正版验证配置（`minecraft_verify_config`）、OAuth 签名密钥、邀请码/活动积分码（`invitation_codes`、`point_codes`）、外部连接器、S3、异地备份配置（`backup_offsite_config`）、Webhook 与插件配置均使用独立的 32 字节设置密钥加密后存入数据库；业务密文（不含待领邀请码/积分码及短期流程状态）随业务备份保存，密钥文件必须单独备份。数据库连接、公开地址与可信代理来自环境变量。
- **单向演进与隔离恢复**：Schema 只向前迁移，不提供降级命令。完整备份恢复与 BS 导入均要求使用匹配版本的程序和独立空目标，且不包含网页会话、游戏令牌与短期流程/挑战状态（如 `oidc_flows`、`minecraft_flows`、`email_change_requests`、`auth_challenges`，详见[备份与恢复](backup-restore.md)及[迁移手册](migration-runbook.md)）。
