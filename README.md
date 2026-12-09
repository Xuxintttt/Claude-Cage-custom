# Claude-Cage Custom

基于 [Lee-xeo/Claude-Cage](https://github.com/Lee-xeo/Claude-Cage) v0.2.5 的 Windows 桌面定制版。本仓库维护工作台、后台任务、下载状态和受控联网恢复的修改，保留上游及第三方许可证。

**当前版本：v0.2.5-custom.4 · Windows x64 · 未签名便携版。**

- [下载当前版本](https://github.com/Xuxintttt/Claude-Cage-custom/releases/tag/v0.2.5-custom.4)
- [更新说明与验证范围](docs/custom-release-v0.2.5-custom.4.md)
- [构建、组件来源与许可证](docs/custom-build-and-sources.md)
- [上游原始说明](UPSTREAM-README.md)

## 本版改动

- **工作台与后台任务**：工作台首页、持久任务区、运行中/需处理/已结束分组；刷新等待真实请求完成，保留过期或失败提示；清理操作以服务端结果为准，任务历史不冒充运行进程。
- **SSH 模式**：每个节点可选择共享 SSH 或独立 SSH 连接，区分草稿和已应用配置；保留网站 SSH 入口。连接示意图中的两条线表示上传/下载，不是实时 SSH 连接数。
- **DNS 转发边界**：将显式 DNS 传输处理放到统一入口，覆盖非标准 opcode，避免其绕回系统默认处理；增加离线回归测试和可重复应用的 Lima 补丁。
- **恢复联网**：恢复已应用的代理配置；检测期间保持外网门关闭，关键检查通过后再放行；恢复动作不重新生成节点配置。
- **下载状态**：修复桌面下载路径、完成状态与清理行为，补充下载与文件操作的离线测试。

## 使用

1. 在 Releases 下载 `Claude-Cage-v0.2.5-custom.4-windows-amd64-portable.zip`，完整解压到独立目录。
2. 保留 `resources/custom-profile`，双击 `Cage.exe`。首次使用需要自行配置节点和初始化环境。
3. 此版默认在软件目录下创建 `Profile`，不附带账号、节点、虚拟机磁盘或个人日志。显式设置 `CLAUDE_CAGE_CONFIG` 会覆盖默认资料位置。
4. 使用自己的节点前先确认配置，等待联网检查通过。软件目录及明确选择的环境存储目录应由使用者自行备份。

本版关闭上游应用自动更新，采用手动更换版本。不要用发布包覆盖正在运行的目录。程序未做 Windows Authenticode 开发者签名。

## 范围

本次发布仅验证 Windows x64 定制版。原生窗口外壳仍为 `0.2.5-custom.1`，内嵌 UI 与后端为 `0.2.5-custom.4`，Mihomo 为 `v1.19.34-cage-studio-ssh.1`；版本差异在包内 `PUBLIC-BUILD.json` 中逐项记录。

随包的云部署 tar 保持上游 v0.2.5 原件，**不包含本次 Windows 修复**。仓库保留上游其他平台代码，但本次未发布或验证这些平台。上游 GitHub Actions 配置归档在 `.github/upstream-workflows/`，本仓库不会自动执行这些工作流。

发布前的离线测试、模拟界面测试和有限实机检查通过，不能据此承诺所有网络场景都不会泄漏，也不承诺账号风控结果。账号登录与在线账号业务未作为本次测试步骤。

## 来源与许可

Claude-Cage 与 agent-vm 的 MIT 许可证、作者署名和第三方声明均保留。修改后的 Mihomo 完整源码位于 [`components/mihomo`](components/mihomo)，使用 GPL-3.0；发布页同时提供与随包 QEMU 对应的源码材料。根 MIT 许可不替代第三方组件自己的许可。

感谢 [Claude-Cage](https://github.com/Lee-xeo/Claude-Cage)、[agent-vm](https://github.com/sylvinus/agent-vm)、[Mihomo](https://github.com/MetaCubeX/mihomo) 及相关依赖项目。SSH 连接实现的移植参考见 [DuskRain networkfix 公开提交](https://github.com/Xuxintttt/duskrain-networkfix/commit/e34a4768d1331a35f7c89c069e3d891ee17c3dcf)。本仓库是独立定制分支。
