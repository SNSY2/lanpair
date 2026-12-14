# 局域网互传

两台电脑在同一局域网内互传文字、截图和文件。只需一台 Windows 电脑运行程序，另一台用浏览器即可加入。两台 Windows 电脑也可以运行同一份程序并查找对方。

**[下载 Windows 64 位免安装版](https://github.com/SNSY2/lanpair/releases/latest)** · [使用说明和常见问题](./使用说明.txt)

## 快速开始

1. 双击运行下载的 `.exe`，保持程序窗口开启。
2. 在另一台电脑的浏览器中打开主机显示的局域网地址，输入 6 位配对码。如果两边都启动了程序，在其中一边点击「查找另一台电脑」即可选择地址。
3. 两边都可以发送文字、粘贴截图或拖入文件。接收方点击「下载」保存副本。

关闭主机程序或更换配对码会清空临时文件和记录，请先保存需要的内容。程序直接通过局域网 HTTP 传输，内容未加密，适合在可信网络中使用。

## 构建

在 Windows x64 安装 Go 1.25 或更高版本。在源码文件夹的 PowerShell 中执行以下命令。

```powershell
go test ./...
go vet ./...
go build -trimpath -buildvcs=false -ldflags "-s -w" -o 局域网互传.exe .
```

发布版带图标和版本资源。如需从 resources 下的源文件重建该资源，请在构建前使用 MinGW-w64 的 GNU windres。

```powershell
windres -i resources/lanpair.rc -O coff -o resources_windows_amd64.syso
```

测试可加 -local 仅监听本机回环地址，加 -no-browser 仅打印管理页链接。程序启动时读取私有 IPv4 地址和子网，用户手动触发设备发现。发现报文仅含协议标识、随机值及回复端口。网页会话使用 HttpOnly Cookie，文件临时副本以 Windows 的 FILE_FLAG_DELETE_ON_CLOSE 打开。

## 模块

- main.go 集成网卡筛选、页面资源、启动与浏览器调用。
- server.go 负责配对、会话、并发上传、文字和下载。
- spool_windows.go 创建退出时自动删除的临时文件。
- discovery.go 负责发送与响应同网段设备发现请求。
- web/ 包含离线网页和图标。
- `*_test.go` 检查配对、传输、重置、发现报文、网段限制和临时文件释放。
