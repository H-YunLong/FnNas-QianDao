# 签到中心 · 飞牛 fnOS 应用

把每天手动点的签到，交给 NAS 自己跑。安装即用，不依赖 Docker、不需要额外运行环境——单个静态二进制自带网页界面与定时器。

![界面预览](docs/preview.png)

## 功能

- **多步骤任务**：先登录拿 Cookie，再签到；步骤可增删、上下移动，前一步的变量供后一步引用（`${cookie}`）。
- **三种定时**：每天固定时间、每隔 N 小时、Cron 五段表达式；可加 0–600 秒随机延迟，避免固定时间特征。
- **结果判定**：期望状态码（`200`、`2xx`、`200,302`）、响应必须包含 / 禁止包含关键字，多个关键字用 `|` 分隔。
- **变量提取**：正则取第 1 个分组写入变量，可设为全局变量跨任务复用；步骤也能自动收集响应 Cookie。
- **失败重试**：任务级重试次数，间隔 5 秒。
- **通知**：Bark、Server 酱、钉钉机器人、飞书机器人、Telegram、自定义 Webhook，按任务选择「每次都通知 / 仅失败 / 不通知」。
- **执行记录**：保留最近 N 条，点开可看每一步的 URL、状态码、耗时与响应片段。
- **数据管理**：配置导入导出（JSON），卸载保留数据目录。
- **在线检查更新**：填写 GitHub 仓库地址或 `version.json` 直链，一键比对版本、查看更新说明；安装包可直接下载到 NAS 并尝试安装。

## 安装

应用中心 → 左下角「手动安装」→ 从电脑上传 `com.yl.signcenter.fpk`。

或 SSH 到 NAS：

```bash
appcenter-cli install-fpk /vol1/1000/下载/com.yl.signcenter.fpk
```

安装完成后桌面出现「签到中心」图标，默认仅管理员可见，端口 `18086`。当前发布包为未签名包，仅供自用；公开分发需用飞牛开发者证书签名。

> 支持 x86_64 与 arm64，包内自带两个架构的二进制，安装时按 CPU 自动选择。

## 三步上手

1. **新建任务**：填任务名、站点备注，选定时方式。
2. **加登录步骤**：填登录接口、账号密码请求体（密码建议放全局变量，用 `${pass}` 引用），在「Cookie 变量名」填 `cookie`，点运行后会自动把响应 Cookie 存进变量。
3. **加签到步骤**：填签到地址，请求头写 `Cookie: ${cookie}`，成功条件填 `签到成功`；先点「运行」调通，再打开启用开关。

变量页可以放账号、密码、Token 等；任务里用 `${名称}` 引用。

## 通知渠道

| 类型 | 需要填 |
| --- | --- |
| Bark | 服务地址（默认 `https://api.day.app`）+ Key 拼在地址里，或直接填完整地址 |
| Server 酱 | SendKey（或完整 `.send` 地址） |
| 钉钉机器人 | Webhook 地址（含 `access_token`） |
| 飞书机器人 | Webhook 地址 |
| Telegram | Bot Token + Chat ID |
| 自定义 Webhook | 接收 `{"title","content","text"}` 的 POST 地址 |

配好点「发送测试」验证。

## 更新

- **应用内（推荐）**：关于 → 版本更新 → 填 `https://github.com/H-YunLong/FnNas-QianDao`（或 `version.json` 直链）→ 检查更新 → **下载到 NAS**。安装包直接下载到 NAS 的应用数据目录，页面显示进度与文件路径，随后可点「立即安装」。
- **自动安装**：应用以 `root` 身份运行（`package/config/privilege` 的 `run-as=root`），可直接调用 `trim-cli` 完成安装；若系统缺少该命令，页面会给出可复制的 SSH 安装命令。
- **手动**：在电脑上下载新 `.fpk`，应用中心「手动安装」覆盖即可，任务 / 变量 / 通知都保留，升级后自动重启服务。

## 数据位置

运行数据在飞牛的应用数据目录（`/vol*/@appdata/com.yl.signcenter`），包含 `config.json`（任务、变量、通知配置、执行记录）和 `info.log`。卸载不会删除该目录。

## 从源码构建

依赖：Go 1.21+、[fnpack](https://developer.fnnas.com/docs/cli/fnpack)、Python 3。

```powershell
# Windows
powershell -File build.ps1
# 同时升版本号（写回 src/main.go 与 package/manifest）
powershell -File build.ps1 -Version 1.1.1
```

产物为 `dist/com.yl.signcenter.fpk`。在 Linux 上可直接用 `fnpack build`，无需 `tools/repack.py`（该脚本仅用于修正 Windows 打包丢失的可执行权限位）。

目录结构：

```
src/          Go 源码（main.go 单文件引擎 + web/index.html 前端）
package/      fpk 工程（manifest、生命周期脚本、图标、桌面入口配置）
tools/        repack.py：修正 fpk 内 Linux 权限位
build.ps1     一键编译 + 打包
version.json  在线更新用的版本清单
```

## 版本记录

- **1.3.1**（2026-12-04）修复自动安装找不到 `trim-cli`：改为在 `/usr/trim/bin` 等目录查找并用绝对路径调用。
- **1.3.0**（2026-12-04）应用改为 `root` 身份运行，一键安装可自动执行；关于页显示运行身份。
- **1.2.0**（2026-12-04）更新包改为下载到 NAS：显示下载进度、落盘路径，支持一键安装，失败时给出 SSH 命令。
- **1.1.1**（2026-12-04）桌面入口改为窗口模式，在飞牛桌面点图标直接应用内打开。
- **1.1.0**（2026-12-03）新增在线检查更新：GitHub 仓库 / `version.json` 更新源、版本比对、更新说明与下载跳转。
- **1.0.0**（2026-12-03）首个版本：多步骤签到、三种定时、随机延迟、失败重试、六种通知渠道、执行记录与配置备份。

## 说明

仅用于给自己拥有或已获授权的账号做自动化签到，请遵守各站点规则；因使用产生的账号风险由使用者自行承担。

## 许可

[MIT](LICENSE)
