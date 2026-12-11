<p align="center">
  <a href="./README.md">English</a> · <strong>简体中文</strong>
</p>

<p align="center">
  <a href="https://reims.dev/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/banner-dark.svg" />
      <img src="./.github/readme/banner-light.svg" width="440" alt="Reims-Go" />
    </picture>
  </a>
</p>

<p align="center">
  <strong>为 Windows 打造的 macOS 虚拟机。图形加速、开箱即用。</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/macOS-Tahoe%2026-3b8cff?style=flat-square&logo=apple&logoColor=white&labelColor=1f2433" alt="macOS Tahoe 26" />
  <img src="https://img.shields.io/badge/Windows-10%20%7C%2011%20x64-3b8cff?style=flat-square&labelColor=1f2433" alt="Windows 10 | 11 x64" />
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><img src="https://img.shields.io/github/v/release/Nwflower/Reims-Go?style=flat-square&label=release&color=3b8cff&labelColor=1f2433" alt="最新版本" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-3b8cff?style=flat-square&labelColor=1f2433" alt="许可证 Apache-2.0" /></a>
  <a href="https://discord.gg/Tj682rW5rS"><img src="https://img.shields.io/badge/Discord-加入-3b8cff?style=flat-square&logo=discord&logoColor=white&labelColor=1f2433" alt="Discord" /></a>
  <a href="https://qm.qq.com/q/TBmRJlVbSo"><img src="https://img.shields.io/badge/QQ%20群-1136042744-3b8cff?style=flat-square&logo=qq&logoColor=white&labelColor=1f2433" alt="QQ 交流群 1136042744" /></a>
</p>

<p align="center">
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><strong>下载</strong></a> ·
  <a href="https://reims.dev/">官网</a> ·
  <a href="https://reims.dev/docs/quick-start">使用文档</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#常见问题">常见问题</a> ·
  <a href="./CHANGELOG.md">更新日志</a> ·
  <a href="#社区">社区</a>
</p>

<br />

<p align="center">
  <img src="./.github/readme/hero.webp" width="100%" alt="Reims-Go 主窗口：浅色外观下的虚拟机页与深色外观下的内核页" />
</p>

<br />

Reims-Go 是社区为 [reims-vgpu](https://github.com/steelbrain/reims-vgpu) 开发的 Windows 桌面客户端，装运行时、下载 macOS、建虚拟机和日常使用都在一个窗口里完成。

> [!NOTE]
> 仍在早期迭代。目前主要在 NVIDIA RTX 显卡和 macOS Tahoe 26 上测试，其他组合欢迎到[社区](#社区)反馈。

<p align="center">
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><img src="https://img.shields.io/badge/下载-Windows%20x64-3b8cff?style=for-the-badge&logo=github&logoColor=white&labelColor=1f2433" alt="从 GitHub Releases 下载" /></a>
</p>

## 功能

### 显卡加速

macOS 的 Metal 图形经 Vulkan 交给 Windows 独显执行。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-gpu-zh-dark.svg" />
    <img src="./.github/readme/feature-gpu-zh-light.svg" width="100%" alt="显卡加速示意图：Metal 应用、客体驱动、虚拟显卡、metal2vulkan、宿主独显" />
  </picture>
</p>

### 装机不用敲命令

安装包直接从 Apple 下载，在恢复模式里点一下就自动开始安装。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-install-zh-dark.svg" />
    <img src="./.github/readme/feature-install-zh-light.svg" width="100%" alt="装机流程示意图：下载和准备自动完成，之后点三下" />
  </picture>
</p>

### 和 Windows 互通

剪贴板、共享文件夹、拖拽传文件和中文输入法都能直接用，也支持 SSH 和 VS Code 远程连接。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-interop-zh-dark.svg" />
    <img src="./.github/readme/feature-interop-zh-light.svg" width="100%" alt="互通示意图：剪贴板、共享文件夹、拖拽、输入法与 SSH" />
  </picture>
</p>

此外还有一键恢复点、秒级派生副本、托盘常驻和命令行操作，更多见[更新日志](./CHANGELOG.md)。

## 快速开始

运行环境需要 64 位 Windows 10 或 11（在 BIOS 中开启虚拟化）、支持 Vulkan 的独立显卡（推荐 NVIDIA RTX）、16 GB 以上内存以及 150 GB 以上非系统盘可用空间。

从 [Releases](https://github.com/Nwflower/Reims-Go/releases/latest) 下载可执行文件并双击运行。

1. 首次启动按引导选择数据目录、检查电脑环境并安装运行时；若未开启系统虚拟化，可一键开启后重启 Windows。
2. 点击侧边栏的新建按钮，安装来源选择「离线安装包」。
3. 启动虚拟机，在恢复终端点击键盘图标自动开始安装，看到「设置助理」后点击「退出恢复模式」。
4. 在虚拟机页 Guest Tools 一行点击「安装…」，再到 macOS 终端运行页面给出的命令。

<details>
<summary>命令行</summary>

```powershell
reims-go doctor | Out-Host                    # 检查电脑环境
reims-go runtime fetch | Out-Host             # 安装运行时
reims-go installer download tahoe | Out-Host  # 下载安装包
reims-go vm create macos-tahoe | Out-Host     # 新建虚拟机
reims-go vm start macos-tahoe | Out-Host      # 启动虚拟机
```

加 `| Out-Host`（cmd 里用 `| more`）是为了让终端等命令执行完；`reims-go help` 列出全部子命令。

</details>

<details>
<summary>从源码构建</summary>

需要 Go 1.26+、Node.js 22、pnpm 10 和 [Wails CLI](https://wails.io/docs/gettingstarted/installation) v2.17.1，在仓库根目录运行 `wails build`，产物在 `build\bin\reims-go.exe`。运行时由 [Reims vGPU fork](https://github.com/reims-go/reims-vgpu) 单独构建。

Apple 芯片 Mac 的实验版使用独立的 Nivfold 运行器，不安装 Windows 的 QEMU 运行时。先在单独检出的 `nivfold` 仓库运行 `sh build.sh`。运行器构建需要带 Swift 6 的 Xcode，运行需要 macOS 13 或更高版本。下例假设两个仓库位于同一个父目录；只构建客户端时可省略 `--runtime`。

```sh
node scripts/build-macos.mjs --runtime ../nivfold/.debug/runs/nivfold/nivfold
.debug/runs/macos-client/reims-go doctor
.debug/runs/macos-client/reims-go
```

在「新建虚拟机」中下载 Apple 为当前宿主提供的兼容恢复镜像，或选择已有的本地 `.ipsw`。「镜像」页也可下载和管理缓存。应用只在你点击下载后传输镜像，下载好的镜像可重复使用。创建会把系统安装到新虚拟磁盘；完成后点击「启动」，在独立窗口里手动完成客体的设置助理。命令行创建使用本地镜像的绝对路径：

```sh
client=.debug/runs/macos-client/reims-go
"$client" vm create --ipsw /absolute/path/to/Restore.ipsw mac-test
"$client" vm list
"$client" vm start mac-test
"$client" vm stop mac-test
```

Windows 上创建的 x86-64 虚拟机和快照不能在原生后端打开。实验版暂不支持快照、挂起、恢复点、共享文件夹或 Reims vGPU。

</details>

## 常见问题

<details>
<summary><b>在非 Apple 电脑上运行 macOS 合法吗？</b></summary>
<br>

macOS 许可协议只允许在 Apple 硬件上虚拟化，请勿用于学习与研究之外的用途。Reims-Go 不分发任何 Apple 文件，安装包由你的电脑直接从 Apple 下载。

</details>

<details>
<summary><b>AMD 显卡或核显能用吗？</b></summary>
<br>

尚待验证。跑不起来时可以在虚拟机设置里把图形切到 VMware SVGA，能用但没有加速。

</details>

<details>
<summary><b>exe 被 Windows 拦截怎么办？</b></summary>
<br>

程序暂未代码签名，点击「更多信息」再点「仍要运行」即可，也可对照发布页的 `SHA256SUMS.txt` 校验文件。

</details>

<details>
<summary><b>需要管理员权限吗？会上传数据吗？</b></summary>
<br>

只有一键开启 WHPX 时需要管理员授权。应用只连接 Apple、GitHub 和插件市场，不收集使用统计。

</details>

<details>
<summary><b>怎么卸载？</b></summary>
<br>

从托盘退出后，删除 exe 和你选的数据目录即可。

</details>

## 插件

在应用的「插件」页可以安装主题、语言包、虚拟机模板等插件，也可以在[官网](https://reims.dev/plugins)浏览；插件导致启动异常时，用 `reims-go --safe-mode` 启动即可跳过。开发插件见 [`pkg/pluginproto`](./pkg/pluginproto)。

## 社区

- 欢迎加入 [Discord 服务器](https://discord.gg/Tj682rW5rS) 参与中英双语交流、排障与硬件实测。
- 中文用户可加入 QQ 交流群 [1136042744](https://qm.qq.com/q/TBmRJlVbSo)。
- 官方插件市场由 [`reims-go`](https://github.com/reims-go) GitHub 组织维护。

问题反馈请提交到 [Issues](https://github.com/Nwflower/Reims-Go/issues)，附上 `reims-go doctor` 的输出。

## 许可与致谢

Reims-Go 采用 [Apache-2.0](./LICENSE) 协议，按「现状」提供。运行时组件的许可证声明见 [`NOTICE.md`](./NOTICE.md)。

感谢 [reims-vgpu](https://github.com/steelbrain/reims-vgpu)、[QEMU](https://www.qemu.org/)、[OpenCore](https://github.com/acidanthera/OpenCorePkg) 和 [Wails](https://wails.io/) 等项目。

欢迎访问社区友链 [LINUX DO](https://linux.do/)。

## Star History

<a href="https://www.star-history.com/#Nwflower/Reims-Go&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date" />
  </picture>
</a>

<br />

<p align="center"><sub>Reims-Go 与 Apple Inc. 及上游 reims-vgpu 项目均无隶属关系。macOS 是 Apple Inc. 的注册商标。</sub></p>
