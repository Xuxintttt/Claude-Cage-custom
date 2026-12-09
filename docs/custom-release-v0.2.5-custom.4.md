# v0.2.5-custom.4

基于 Claude-Cage v0.2.5 的 Windows x64 定制便携版，包含工作台、受控联网恢复、下载与后台任务改进。

## 下载

普通使用者下载 `Claude-Cage-v0.2.5-custom.4-windows-amd64-portable.zip`，完整解压后运行 `Cage.exe`。包内不含账号、节点、虚拟机磁盘或个人日志；首次使用需自行配置。

`SHA256SUMS` 提供所有附件的 SHA-256。Windows 可运行 `Get-FileHash .\Claude-Cage-v0.2.5-custom.4-windows-amd64-portable.zip -Algorithm SHA256` 并与校验文件比较。

## 改动

- 更新工作台首页、持久后台任务区及每节点 SSH 共享/独立模式。
- 修复 DNS 显式传输处理仅覆盖部分消息类型的问题，统一入口并覆盖非标准 opcode。
- 修复代理停止后的恢复流程：启动已应用配置，检查通过之前保持外网关闭，恢复时不重写节点配置。
- 修复桌面下载路径、完成状态及清理行为；界面操作结果与后端状态保持一致。
- 后台任务按状态分组，刷新等待请求结束，显示过期与错误状态；清退/清理以服务端返回为准，保留任务历史。

## 已完成的验证

- 下载及文件操作离线 Python 回归：36 项通过。
- 后台任务模型：17 项通过。
- 代理配置保持、漂移拒绝、手动恢复与清理边界的限定 Go 单测通过；DNS 入口的 UDP/TCP 封堵与兼容用例通过。DNS 整包测试所需的一个测试依赖未在离线缓存中，因此这里仅报告限定 DNS 源文件测试，未声称整包通过。
- 下载、后台任务刷新和清理的三个隔离浏览器 smoke 场景通过。
- UI 生产构建的 36 个资源完整性检查通过，相关文件 ESLint 检查通过。
- 在账号退出的既有环境中，完成代理停止到恢复的有限实机检查：238 个有效门状态采样，未观察到检查未完成时放行；11 项关键检查通过后进入 open。
- 对比检查的 8 份既有设置文件字节未变。
- 发布副本使用空白独立 Profile 的原生窗口启动自检通过，通信桥就绪、无 JavaScript 错误、退出后无测试进程残留；真实安装的三份关键配置前后字节未变。

以上是有界验证，不是所有网络与下载场景的完整安全审计；未用已登录账号执行业务请求，不对账号风控作保证。为保护隐私，公开包仅提供验证结论，不包含本机诊断原始记录。

## 组件与限制

| 组件 | 版本 |
| --- | --- |
| Claude-Cage 上游 | v0.2.5 / `181d28f9d50aeb692653c4a4c67e42e30eb6b280` |
| 后端与内嵌 UI | 0.2.5-custom.4 |
| 原生 Windows 窗口外壳 | 0.2.5-custom.1，沿用已验证二进制 |
| Mihomo | v1.19.34-cage-studio-ssh.1 |
| 云部署工具包 | 上游 v0.2.5 原件，不含本次 Windows 修复 |

这是未签名便携版，上游应用自动更新已关闭。SSH 图上的两条线是上传/下载示意；本版没有新增实时 SSH 会话数显示。

## 源码附件

- `Claude-Cage-v0.2.5-custom.4-source.tar.gz`：本发布提交的全部源码，含 `components/mihomo` 完整修改源码。
- `mihomo-v1.19.34-cage-studio-ssh.1-source.tar.gz`：同一 Mihomo 源码的独立附件。
- `qemu-11.1.0-windows-full-source.tar.gz`：上游发布的对应 QEMU 完整源材料，含绑定构建身份的清单。
- QEMU changes 与 keycodemapdb 附件：保留上游对应材料。

详见仓库中的 [构建与来源说明](https://github.com/Xuxintttt/Claude-Cage-custom/blob/v0.2.5-custom.4/docs/custom-build-and-sources.md)。感谢上游 Claude-Cage、agent-vm、Mihomo 和依赖项目；原有许可证和作者声明均保留。
