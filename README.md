# ProxyPulse

**在几十条代理线路里，帮你挑出真正不卡的那几条。**

ProxyPulse 是一款面向普通用户的 **macOS 原生代理线路健康体检与持续守线工具**。它不只看冷冰冰的 Ping 延迟，而是模拟你真实的上网场景，把「刷网页很快、一开视频会议就卡死」「放一会儿就假死断流」的假健康线路揪出来，并用一眼能看懂的**人话结论**告诉你每条线路到底适合干什么。

![macOS 13+](https://img.shields.io/badge/macOS-13.0%2B-000000?logo=apple)
![License: GPL-3.0](https://img.shields.io/badge/License-GPL--3.0-blue.svg)
![Built with Go](https://img.shields.io/badge/Built%20with-Go%20%2B%20Metal%20UI-00ADD8)

---

## 为什么需要 ProxyPulse？

日常用代理时，你大概率踩过这些坑：

- **延迟看着很低，用起来却很卡**：客户端里测出来才 `80ms`，可一开视频会议、共享屏幕或远程桌面，画面立马卡成 PPT；
- **放一会儿就「发呆」**：网页打开好好的，切出去聊会儿天再回来，页面转圈半天、SSH / 终端悄无声息断掉，必须刷新或重连才能醒；
- **线路太多挑花眼**：一个订阅里几十上百条节点，或者手头同时有两三个备用订阅，根本分不清哪条最适合日常主力、哪条晚高峰最稳。

原因很简单：**传统测速只测了「轻轻敲一下门要多久」**，却没测过「持续传文件堵不堵」「一直连着会不会中途断」「视频流发包抖不抖」。

ProxyPulse 做的事情，就是替你把每条线路都按真实日常场景走一遍，直接给出结论：**闭眼当主力**，还是**只适合刷网页**，还是**晚高峰容易抽风**。

---

## 界面一览

### 1.「选线」全景视图 — 好线路自动排在最前面
导入你的订阅或本地配置后，一键即可批量摸底。测完后自动按体感分组为**「一路顺流」**和**「各有脾气」**，一眼锁定当下最稳的那条主力线。

![ProxyPulse 选线全景视图](docs/images/workbench-light.png)

### 2. 人话体检报告 — 直接告诉你适合做什么
点开任意一条线路，右侧滑出详细体检卡片：不用懂专业术语，直接用四大日常场景告诉你结果——**刷网页、用 AI、挂 SSH、开视频/推流**。如果你是进阶用户，点开底部的「深入底层网络数据」也能看到完整指标。

![ProxyPulse 线路详情抽屉](docs/images/detail-drawer-dark.png)

### 3. 并排对比 — 纠结选哪条？拉出来直接比
在两条或多条候选线路之间拿不定主意时，勾选后点击「并排看看」，ProxyPulse 会把它们的核心体验摆在一起，并直接给出一句推荐结论。

![ProxyPulse 多线路并排对比](docs/images/compare-light.png)

### 4.「守线」持续监控 — 藏在菜单栏里帮你盯着晚高峰
选几条常用的主力线放进「守线」，它会在后台低强度持续记录每条线的在线率、延迟曲线和波动瞬间。关掉主窗口后可**常驻 macOS 顶部菜单栏**，不打扰日常工作。

![ProxyPulse 守线监控视图](docs/images/monitor-dark.png)

---

## 核心特色

- **不说黑话，按场景给结论**：直接给出「刷网页 / 用 AI / 挂 SSH / 视频与推流」四项红绿灯结论，拒绝满屏看不懂的缩写。
- **专抓「假健康」线路**：除了多目标连通性与长连接静默保活，还内置了轻量级**持续上行 + 实时 UDP 推流**检测，精准揪出「下行飞快、一推流就堵死」的线路（[了解背后原理](docs/realtime-uplink-health-check.md)）。
- **多订阅合并管理**：同时导入多个订阅或本地配置文件，自动合并到统一列表并标注来源，支持按地区、关键字、星标收藏快速筛选，也可以随时单独停用某个配置。
- **不用关掉你现有的代理软件**：很多测速工具在系统开着 Surge / Clash 等 TUN 代理时会测不准。ProxyPulse 会自动识别真实物理网卡并绕过本机 TUN 代理，**边正常上网边测出线路真实表现**。
- **原生轻量，常驻菜单栏**：纯 Go 编写、Metal GPU 原生渲染，没有浏览器套壳，启动秒开、内存占用低；支持浅色 / 深色 / 跟随系统外观，关闭窗口可收起到顶部菜单栏继续后台「守线」。
- **历史记录与报告导出**：自动保存历史体检记录（可区分闲时与晚高峰），并支持一键导出 Markdown 报告或 JSON 数据。

---

## 三步快速上手

1. **导入线路**
   打开 ProxyPulse，点击右上角的 **线路源** 图标，可以通过以下任意方式添加线路：
   - 粘贴远程**订阅链接**（支持后续一键刷新）
   - 导入本地 **Clash / mihomo YAML** 配置文件
   - 直接**粘贴配置内容或节点分享链接**
   > 第一次体验也可以直接点击首页的 **「先用示例体验」**，先熟悉界面再导入自己的线路。

2. **在「选线」里快速摸底**
   - 节点很多时，先用顶部的地区标签（如新加坡、日本、香港、美国）筛选出你常去的地区；
   - 点击右上角 **「试全部」**（默认「全面试线」，也可切换为更快的「快速筛查」）；
   - 等十几秒，就能在 **「一路顺流」** 里直接看到最推荐的主力线路，顺手点亮星标收藏。

3. **在「守线」里长期观察主力线**
   - 切到顶部 **「守线」** 标签，勾选你挑出来的 2～5 条常用线路，选择合适的探活间隔（默认每 30 秒，几乎不耗流量）；
   - 点击开始后即可直接关闭主窗口，应用会自动收起到顶部菜单栏默默记录，随时点开查看最近 5 分钟 / 15 分钟 / 1 小时或全程的稳定性曲线。

---

## 隐私与安全说明

ProxyPulse 非常重视你的配置与网络隐私：

- **100% 纯本地运行**：不需要注册账号，不包含任何统计、埋点、广告或遥测上报。
- **订阅与节点信息绝不外传**：你导入的订阅链接、配置文件与体检历史**仅保存在本机** `~/Library/Application Support/proxypulse/` 目录中，随时可在应用内删除或直接清理该目录。
- **所有网络请求均透明可控**：应用仅在你主动刷新订阅或点击开始检测时，通过你选定的代理节点向公开检测端点与常见服务站点发起探活请求。

---

## 安装与从源码构建（macOS）

### 运行环境要求
- **操作系统**：macOS 13.0（Ventura）及以上（支持 Apple Silicon 与 Intel）
- **构建环境**：Go（项目使用 `core/go.mod` 中声明的 Go 版本，支持 Go 自动工具链）与 Xcode Command Line Tools

### 一键打包为 macOS 应用（`.app`）

```bash
# 1. 克隆仓库
git clone https://github.com/AFutureD/socks-health-tester.git
cd socks-health-tester

# 2. 构建自包含原生 macOS 应用到 build/ProxyPulse.app
./scripts/build_macos.sh

# 3. 启动应用
open build/ProxyPulse.app
```

> **提示**：你也可以直接把生成的 `build/ProxyPulse.app` 拖进 `/Applications`（应用程序）文件夹中长期使用。如果首次打开时 macOS 提示未签名开发者应用，可在「系统设置 → 隐私与安全性」中点击允许打开。

### 开发模式直接运行

```bash
cd core
go run ./cmd/proxypulse
```

运行单元测试：

```bash
cd core
go test ./...
```

---

## 常见问题（FAQ）

<details>
<summary><b>体检一次会消耗很多流量吗？</b></summary>

不会。ProxyPulse 的定位是「线路健康体检仪」，而不是重型满速下载测速器：
- **全面试线**：单条线路总共仅消耗约 **2 MB** 流量，即可完成多源延迟、长连接保活、持续上行与实时 UDP 推流检测；
- **快速筛查**：流量消耗更低，适合一次性快速过滤大批量节点；
- **后台守线**：默认每 30 秒仅发 1 次极轻量的 TLS 探活，挂一整天也几乎不占流量。
</details>

<details>
<summary><b>支持哪些代理协议和配置格式？</b></summary>

ProxyPulse 内嵌了完整的 `mihomo` 代理内核，支持常见的 Clash / mihomo YAML 配置、Base64 订阅及常见节点分享链接，涵盖 Shadowsocks (SS)、Trojan、VMess、VLESS、Hysteria2、TUIC、AnyTLS、SOCKS5 等主流协议。
</details>

<details>
<summary><b>为什么已经开着 Clash / Surge 了还能测准？</b></summary>

启动时 ProxyPulse 会自动探测你的真实物理网卡（如 Wi-Fi / 以太网）和系统中的虚拟网卡（如 `utun`），在发包时直接绑定物理网卡出网，从而绕过本机代理的 Fake-IP 与 TUN 接管，避免出现「套娃测速」导致的失真。你也可以在「设置」底部看到当前识别到的物理网卡状态。
</details>

<details>
<summary><b>支持 Windows 或 Linux 吗？</b></summary>

目前的桌面图形界面基于 macOS 原生 Metal GPU 渲染，仅支持 **macOS 13.0+**。仓库中同时保留了独立无头探测服务 `core/cmd/healthcore`，供有需要的开发者在其他平台或脚本中通过本地 HTTP API 调用核心检测能力。
</details>

---

## 进阶文档

- [为什么增加「持续上行、Bufferbloat 与实时 UDP 媒体流」健康检查](docs/realtime-uplink-health-check.md) — 详细解释为什么很多「测速拿高分」的线路一开视频会议就卡死，以及 ProxyPulse 的探针设计原理。

---

## 致谢 / Credits

- 界面图标采用 [**Kubai Icons**](https://github.com/kubai087/kubai-icons)（`kubai-line` 与 `kubai-duotone` 图标集，Copyright © 2026 Kubai087 and the Kubai Icons contributors，[MIT License](core/internal/uiapp/assets/icons/LICENSE-ICONS)）。
- 原生 macOS Metal UI 基于 [**MyGo**](https://github.com/egoist/mygo)（MIT License）。
- 代理协议内核基于 [**mihomo**](https://github.com/MetaCubeX/mihomo)（GPL-3.0 License）。

---

## 开源协议

本项目基于 [**GNU General Public License v3.0 (GPL-3.0)**](LICENSE) 开源。
