# 备份与恢复

WishingSkin 提供应用层的完整离线备份与恢复工具（不执行 SQL dump，也不能替代 BS 迁移快照）。当前备份格式为 `1`，要求目标数据库与当前程序 schema 版本完全一致（当前为 schema 32），不支持跨版本自动恢复或 schema 降级。旧 schema 备份必须先用对应旧版本恢复到独立空目标，再由新程序执行 `migrate` 升级。

## 备份包含与排除的内容

### 会保存在备份中的数据

备份目录由完成清单 `manifest.json`、各业务表 JSONL、`textures/` 以及动态插件 `plugins/` 组成，完整保留：

- 账号（含 `users.created_at`）、密码哈希与盐、邮箱验证状态、加密的 TOTP 密钥与恢复码摘要、Passkey 公钥凭证（`user_passkeys`）、用户安全与 2FA 偏好（`user_security_preferences`）、OIDC / 外部身份绑定、正版 Minecraft 验证绑定（`minecraft_verifications`）、OAuth2 客户端与权限范围（`allowed_scopes`）、个人资料与头像设置。
- 角色 UUID 与外观绑定、角色穿搭套装（`character_outfits`）、材质记录与物理文件（含已下架文件）、审核元数据、个人衣柜与别名、精选材质合集（`texture_collections`、`texture_collection_items`）、个人通知收件箱记录（`user_notifications`），以及材质点赞记录（`texture_likes`）。
- 站点设置（含品牌、Logo、主题包、自定义主题包及资源 `custom_theme_packs` / `custom_theme_pack_assets`、导入的方块/粒子贴图、自定义字体、首页区块与背景、公告格式、官方模块配置与 Yggdrasil 签名私钥）、迁移状态、管理审计及字段级变更详情、举报记录、积分余额与流水，以及从 BS 迁入的只读 `legacy_reports` 历史。
- 大整数统一以十进制字符串编码，防止精度丢失；`NULL` 原样保留。每张表记录行数和 SHA-256，每份受引用材质记录大小和独立 SHA-256（孤立文件、临时文件与旧迁移清单不复制）。

### 不保存在备份中的数据

- **短期会话与凭据**：网页会话、游戏令牌、进服记录、邮件验证/找回链接、更换绑定邮箱待确认申请（`email_change_requests`）、短期 WebAuthn/安全校验挑战（`auth_challenges`）、邀请码、活动积分码与兑换记录（`point_codes`、`point_code_redemptions`）、OIDC/OAuth2/正版验证短期流程状态（`minecraft_flows`）及待投递扩展事件均不备份，恢复后全部失效（用户重新登录、重新发起改绑或重新发放激活码即可，原库凭据不会被导出撤销）。
- **环境配置与设置密钥**：`WS_PUBLIC_URL`、数据库连接和代理配置来自环境变量，需另行记录。**32 字节设置密钥**（默认位于 `<WS_TEXTURE_DIR>/.settings.key`，或由 `WS_SETTINGS_KEY_FILE` 指定）**不会进入业务备份，必须单独安全备份并严格控制访问权限**。
- **迁移状态约束**：存在 `pending` 迁移任务时会阻止备份；`partial` 状态原样保留。

> [!CAUTION]
> 备份内含签名私钥和业务密文，且本地备份目录格式本身不加密（异地 S3 同步归档可另行开启口令加密），请存放在受控目录中（Linux / macOS 建议设置目录权限 `0700`、密钥文件 `0600`；Windows 的 `0600` 权限不能代替 NTFS ACL）。恢复完成后、启动服务前，须将原 32 字节设置密钥放回目标配置路径（若使用默认路径，请等 `restore` 创建完材质目录后再放入）。缺少或放错密钥会导致程序拒绝启动或 `/readyz` 返回 503，丢失密钥意味着已加密的服务凭据无法解密。

## 配置备份路径（Docker 与 Linux）

后台「站点设置 → 存储与备份 → 独立备份目录」要求填入满足以下校验规则的路径（源码见 `independentBackupDirectory`）：

1. **必须是绝对路径**：例如 `/data/backups` 或 `/var/backups/wishingskin`，不接受相对路径。
2. **目录须提前存在且可写**：程序校验时会检查目标目录是否已存在且运行用户拥有读写权限，不会自动替你创建顶级备份根目录。
3. **与材质目录严格分离**：经符号链接解析（`EvalSymlinks`）后的真实路径不能与 `WS_TEXTURE_DIR` 相同，也不能互为父子目录（例如材质目录在 `/data/textures` 时，备份目录不能放在 `/data` 或 `/data/textures/backups`）。

### Docker / Docker Compose 部署配置备份路径

官方 `Dockerfile` 以非特权用户 **`USER 65532:65532`** 运行，并在镜像中预创建了 `/data/textures` 与 `/data/backups`（属主均为 `65532:65532`）。

- **使用默认命名卷（最简单）**：`deploy/compose.postgres.yaml` 与 `deploy/compose.mysql.yaml` 已将独立命名卷 `backups` 挂载到容器内 `/data/backups`。启动后直接在后台「独立备份目录」填写 **`/data/backups`** 即可。
- **使用宿主机绑定目录（Bind Mount，推荐用于异机同步/集中备份）**：如果你想把备份直接落盘到宿主机指定目录（如 `/srv/wishingskin/backups`），**必须提前在宿主机创建目录并把属主设为 `65532:65532`**，否则容器内进程无法写入：

```bash
# 1. 在宿主机创建独立于材质目录的备份目录并赋权给容器 UID/GID 65532
sudo mkdir -p /srv/wishingskin/backups
sudo chown -R 65532:65532 /srv/wishingskin/backups
sudo chmod 0750 /srv/wishingskin/backups
```

然后在编排文件（如 `deploy/compose.postgres.yaml`）中将 `backups:/data/backups` 改为宿主机绑定挂载（SELinux 开启的系统请追加 `:Z` 标签，如 `/srv/wishingskin/backups:/data/backups:Z`）：

```yaml
    volumes:
      - textures:/data/textures
      - /srv/wishingskin/backups:/data/backups
```

修改编排后重建容器（`docker compose --env-file .env -f deploy/compose.postgres.yaml up -d app`），随后在后台「独立备份目录」**填写容器内挂载路径 `/data/backups`**（不要填写宿主机路径 `/srv/wishingskin/backups`）。

> [!NOTE]
> 命名卷与普通绑定目录仍位于同一宿主机；请按灾备要求定期将备份目录与 32 字节设置密钥（`.settings.key`）同步到异地或离线介质，切勿执行 `docker compose down -v`。

### Linux 原生部署配置备份路径

如果以二进制方式直接部署在 Linux 服务器（如运行在专用系统账号 `wishingskin` 下），请先准备一个与 `WS_TEXTURE_DIR` 完全分离的目录，并赋予运行用户完整读写权限：

```bash
# 假设材质目录 WS_TEXTURE_DIR=/var/lib/wishingskin/textures
sudo mkdir -p /var/backups/wishingskin
sudo chown -R wishingskin:wishingskin /var/backups/wishingskin
sudo chmod 0750 /var/backups/wishingskin
```

然后登录管理后台，在「站点设置 → 存储与备份 → 独立备份目录」中填入 `/var/backups/wishingskin` 并保存。

- **`systemd` 安全加固注意事项**：若 `wishingskin.service` 启用了 `ProtectSystem=strict` 或 `ProtectHome=yes` 等沙箱指令，必须同时把备份目录加入 `ReadWritePaths=`，否则保存或执行定时备份时会触发 `read-only file system` / `permission denied`：

```ini
[Service]
User=wishingskin
Group=wishingskin
ProtectSystem=strict
ReadWritePaths=/var/lib/wishingskin/textures /var/backups/wishingskin
```

修改 unit 后执行 `sudo systemctl daemon-reload && sudo systemctl restart wishingskin` 生效。

### 常见路径报错排查

| 现象或报错原因 | 排查与处理方式 |
| --- | --- |
| 保存运维设置提示目录无效 / 不存在 | 确认填写了绝对路径，且目录已在宿主机/容器内提前 `mkdir` 创建；Docker Bind Mount 须确认已在后台填写容器内路径 `/data/backups` 而非宿主机路径 |
| 提示备份目录不能与材质目录重合或嵌套 | 确认备份路径与 `WS_TEXTURE_DIR`（含软链真实路径）相互独立，不要放在同一父目录包含关系下 |
| Docker 备份任务失败（Permission denied） | 在宿主机对绑定目录执行 `sudo chown -R 65532:65532 <宿主机备份目录>`；若启用了 SELinux，挂载参数补充 `:Z` |
| Linux `systemd` 环境备份失败（Read-only file system） | 检查 service 文件的 `ReadWritePaths=` 是否包含该备份目录及所属服务用户是否有 `0750`/`0700` 权限 |

## 动态插件备份边界

- 已安装包与保留旧包的 ZIP、权限确认、启停配置、KV 数据和受管理前缀的插件 SQL 表（二进制列以 Base64 编码）会一并备份；暂存但未安装的升级包不会在恢复时执行。
- 恢复过程不会启动插件进程。无 SQL 状态的纯核心数据可在 MySQL 与 PostgreSQL 间跨引擎恢复；含插件 SQL 表时须恢复到相同数据库引擎。
- 含生成列、循环外键依赖或缺少重建包的插件 SQL 表会导致导出失败，此类插件需自行提供备份流程；插件写入宿主磁盘的其他外部文件也需单独备份。
- 自定义 `WS_PLUGIN_DIR` 时，恢复前请将其指向新的空目录（与源备份互不包含）。注意 MySQL 插件 DDL 失败无法整体回滚，如遇错误请换用全新空数据库重试。

## 后台定时备份与校验

在后台“站点设置 → 存储与备份”中可配置每日定时备份：

- 按 24 小时制和 IANA 时区名称（如 `Asia/Shanghai`、`UTC`）执行，默认模板为北京时间每日 `03:00`，保存并启用后生效；调度器每分钟检查一次。
- 每个本地日期最多自动尝试一次（手动备份不消耗当日定时名额）；服务在当日设定时间之后启动会补做一次，不补跑历史日期。遇夏令时跳时会在跳时后补做，重复时刻只执行一次。若从旧版“间隔小时”升级，需重新设定时间、时区并启用。
- **保留份数**：设为 `0` 表示全部保留。后台生成的新备份须同时通过完整性与来源核验后，才会清理超出份数的旧后台备份；手动 CLI 备份、损坏或未完成的备份不参与自动清理。
- **来源核验**：若源材质文件与记录的摘要不一致，备份会直接中止；无法追溯来源摘要的旧材质仍可正常恢复，但包含此类材质的备份不计入自动保留份数，也不会触发旧备份清理。
- 后台“备份列表”支持在线触发完整性校验、手动触发「同步至异地 S3」（`POST /api/admin/backups/{id}/sync-offsite`）并查看恢复指引，实际恢复始终通过停站 CLI 完成，不在线覆盖运行中的站点。

### 异地 S3 备份同步与加密归档

在「管理后台 → 站点设置 → 存储与备份 → 异地备份同步」中可配置自动或手动异地上传：

- **存储目标模式**：可选 `reuse_object_storage`（直接复用已启用的站点 S3 对象存储连接参数，使用独立对象前缀，默认 `backups`）或 `custom_s3`（配置单独的 S3 Endpoint / Bucket / Region / AccessKey / SecretKey，支持连通性测试）。
- **加密归档与解密**：未开启加密时打包上传为 `.tar.gz`；启用 `encrypt` 后必须设置独立的 8–256 位归档口令（不复用站点设置密钥，请务必单独妥善离线保管），系统使用 Argon2id 派生密钥并以分块 AES-256-GCM 认证加密打包为 `.tar.gz.wsenc`，两种模式均会同步上传伴随校验文件 `<归档名>.sha256`。恢复时先执行 `wishingskin decrypt-backup --input <归档路径> --output <目标目录> [--passphrase-file <口令文件>]`（或通过环境变量 `WS_BACKUP_PASSPHRASE` 传入口令）解包为标准备份目录，再按停站 `restore` 步骤恢复。
- **远程保留与事件通知**：支持设置远程保留份数 `keepRemote`（按文件名时间戳清理超出份数的历史归档），每次定时或手动同步完成后会发射 `backup.completed` 或 `backup.failed` Webhook/插件事件。

## 离线 CLI 备份与恢复步骤

执行前请停止所有 WishingSkin 实例、迁移器及其他写入进程（`--offline` 为人工停写确认，程序不会远程停机）。目标父目录必须已存在，备份与恢复路径均须为全新目录，且与源材质目录互不包含。

### 原生部署示例

**Linux / macOS**：

```bash
# 1. 停止所有写入后，在当前版本环境导出备份
mkdir -p backups
./bin/wishingskin backup --offline --directory backups/site-20261029

# 2. 在全新空数据库和尚不存在的材质目录上恢复
export WS_DATABASE_DSN='connection-to-isolated-empty-target'
export WS_TEXTURE_DIR='data/restored-textures'
mkdir -p data
./bin/wishingskin migrate
./bin/wishingskin restore --offline --directory backups/site-20261029
```

**Windows (PowerShell)**：

```powershell
# 1. 停止所有写入后，在当前版本环境导出备份
New-Item -ItemType Directory -Force backups | Out-Null
.\bin\wishingskin.exe backup --offline --directory backups/site-20261029

# 2. 在全新空数据库和尚不存在的材质目录上恢复
$env:WS_DATABASE_DSN='connection-to-isolated-empty-target'
$env:WS_TEXTURE_DIR='data/restored-textures'
New-Item -ItemType Directory -Force data | Out-Null
.\bin\wishingskin.exe migrate
.\bin\wishingskin.exe restore --offline --directory backups/site-20261029
```

### Docker Compose 停写备份示例

```bash
docker compose --env-file .env -f deploy/compose.postgres.yaml stop app
docker compose --env-file .env -f deploy/compose.postgres.yaml run --rm --no-deps app backup --offline --directory /data/backups/site-20261029
```

MySQL 部署将编排文件替换为 `deploy/compose.mysql.yaml`，备份完成后再重新启动 `app`。

### 恢复校验与空目标要求

- `backup` 与 `restore` 均不自动升级数据库，恢复前须先用匹配版本运行 `migrate`。
- 目标库只允许存在初始化默认设置（角色上限 1、默认注册模式、关闭全零积分规则、默认首页区块），存在任何业务数据或非默认设置都会阻止恢复；目标材质目录即使为空也不可提前创建。
- 恢复时先校验清单版本、表结构、行数、摘要与材质清单，再复制文件并执行匹配的插件 SQL 迁移，随后在同一业务事务中写入核心行与插件数据（插件 DDL 在事务前执行）。

## 中断处理与切换

- 导出最后才写入 `manifest.json`，缺少或损坏清单的备份无法恢复；导出失败后保留现场，排查后换新目录重跑。
- 恢复开始会写入 `.restore-incomplete.json`，数据库提交成功后改名为 `.restore-complete.json`。发生错误或提交结果不确定时，先核对数据库持久状态，不要盲目删标记或复用原目录。
- 体积限制：单条 JSONL 行上限 64 MiB，清单上限 32 MiB（BS 快照整体上限 64 MiB），超出即中止不截断。
- 核对恢复实例无误后再切换流量；切换后产生的新数据不会回到旧备份，如需回退请做好停写与增量数据处理。
