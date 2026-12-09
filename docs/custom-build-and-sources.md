# 定制版构建与组件来源

## 来源

本发布基于公开上游 `Lee-xeo/Claude-Cage` 提交 `181d28f9d50aeb692653c4a4c67e42e30eb6b280`。公开定制提交汇总工作台和 custom.2 至 custom.4 的修复；原始内部开发记录不属于发布内容。

`components/mihomo` 是独立 Mihomo 源码快照，来自构建时提交 `9012f4e4d998a1303e17950553a777a8c1741037`，基于 v1.19.34。SSH 修改参考 [公开移植提交](https://github.com/Xuxintttt/duskrain-networkfix/commit/e34a4768d1331a35f7c89c069e3d891ee17c3dcf)。请保留其中的 GPL-3.0 LICENSE。

DNS 后续修复位于 `patches/lima/0066-dns-all-opcodes-transport.patch`；实际参与构建的代码位于 `third_party/lima`。该补丁用于上游已带 Cage 补丁的基线，不应直接套用到任意 Lima 版本。

## Windows 构建

现有入口是 `scripts/build-custom-windows.ps1`，需要 PowerShell 7、Go、Node/npm、uv 及 `global.json` 指定的 .NET SDK。使用 `ui/package-lock.json` 安装前端依赖。源模块要求 Go 1.26.10 或以上；本次二进制使用 Go 1.27.4。

脚本的 `RuntimeSource` 必须是干净上游 v0.2.5 Windows 运行时目录，含 `Cage.install-files.json`。该清单固定 SHA-256 为：

```text
0be98b012f5f4c7bbc25494d5bf94643373e737a1fdd75947e360f62b05da86e
```

先独立编译 Mihomo。以下示例在 PowerShell 的 `components/mihomo` 目录执行，生成文件放入独立构建目录：

```powershell
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:GOAMD64 = 'v1'
$env:CGO_ENABLED = '0'
go build -trimpath -tags with_gvisor -ldflags '-s -w -X github.com/metacubex/mihomo/constant.Version=v1.19.34-cage-studio-ssh.1' -o ../../_output/mihomo.exe .
```

然后在仓库根目录执行（路径为示例）：

```powershell
$mihomo = (Resolve-Path .\_output\mihomo.exe).Path
$mihomoHash = (Get-FileHash $mihomo -Algorithm SHA256).Hash
.\scripts\build-custom-windows.ps1 `
  -RuntimeSource 'D:\build\upstream-v0.2.5' `
  -OutputRoot 'D:\build\custom4' `
  -Version '0.2.5-custom.4' `
  -MihomoPath $mihomo `
  -MihomoSha256 $mihomoHash
```

工具不在 PATH 时可通过 `-Go`、`-DotNet`、`-Node`、`-Npm`、`-Uv` 显式指定。脚本会准备嵌入资源、构建前端和后端，并从固定清单复制上游资源。不要把已经登录或运行过的 Profile 作为运行时源打包。

本次发布保留已验证的 custom.1 原生窗口外壳，并使用 custom.4 后端与 UI。完整重建会生成带新版本信息的原生外壳。编译器、时间戳和签名也可能影响二进制，因此上述流程不声称与发布包逐字节可复现。发布包内 `PUBLIC-BUILD.json` 与附件 `SHA256SUMS` 记录实际交付内容。

## QEMU 与运行时

运行时来自上游 [v0.2.5 发布](https://github.com/Lee-xeo/Claude-Cage/releases/tag/v0.2.5)，未改动 QEMU。对应源材料随本发布镜像提供。

- QEMU commit：`e470268ff446ec56728215a987ed166d5ed8fb64`
- 完整源码附件 SHA-256：`7c11f44bd0dc560009e85e81b728c28aa384db469e4a5646cb562916a08b0fab`
- 运行时绑定的 unsigned manifest SHA-256：`2cbbbc7caeeaf9a7fb94595cb982b87fad26ced8282d60e6544d76a352ba9845`

`scripts/windows-common.ps1` 的 `Get-WindowsQemuSourceManifestHash` 读取归档内 `source/cage/cage-build.json`，用于比较上述构建身份。QEMU、固件和链接库的源包、补丁及构建材料以完整归档为准。

`UPSTREAM-RUNTIME-MANIFEST.json` 表示上游资源来源；后端和 Mihomo 已替换，不能用该上游清单证明定制二进制仍与官方相同。包内 Mihomo NOTICE 中旧的 `CUSTOM-BUILD.json` 引用由本次公开的 `PUBLIC-BUILD.json` 承接。

## 发布边界

干净包按资源清单逐项复制，只添加经过校验的定制二进制、资料隔离标记与公开元数据。禁止加入 Profile、账号数据、节点配置、虚拟机磁盘、备份与本机诊断日志。云部署 tar 保持上游原件，本次修复仅覆盖 Windows 本地版本。

根目录的 LICENSE、NOTICE、THIRD_PARTY_LICENSES 以及 `resources/licenses` 内声明全部保留。上游工作流归档到 `.github/upstream-workflows`，避免本定制仓库沿用原项目的部署和签名流程。
