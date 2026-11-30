# WinTreeCompare

直接读取 NTFS `$MFT` 的 Windows 磁盘快照对比工具。数秒扫描整盘，记录一份轻量快照；多次扫描之间一键对比，直观查看哪些目录和文件变大或缩小。

![License: GPL-3.0](https://img.shields.io/badge/License-GPLv3-blue.svg)

## 截图

对比模式：两份快照之间的目录/文件大小变化，红色为变大，绿色为变小。

![对比视图](doc/screenshot-compare.png)

浏览模式：把单份快照展开成目录树，按大小排序，快速定位最占空间的目录。

![浏览视图](doc/screenshot-browse.png)

设置：语言、主题，以及系统文件删除保护。

![设置](doc/screenshot-settings.png)

## 功能

- **直接读取 `$MFT`**：绕过逐目录遍历，直接解析 NTFS 主文件表，整盘扫描通常在数秒到十几秒内完成。
- **快照记录**：每次扫描保存为一份紧凑快照文件（`.wtc`），可长期保留、随时重开。
- **快照对比**：任选两份快照作为"基准"和"当前"，逐目录比对大小变化，红色表示变大、绿色表示变小，并汇总总占用与可用空间变化。
- **目录树浏览**：把单份快照展开为可逐层展开的目录树，按大小、修改时间、创建时间排序，快速找到占空间的"元凶"。
- **系统文件保护**：Windows 内置系统文件（`$MFT`、`$Bitmap`、`swapfile.sys`、`hiberfil.sys`、`$RECYCLE.BIN` 等）以绿色标出；默认禁止删除或移入回收站，避免误操作。
- **多语言与主题**：内置中文 / English 界面，支持跟随系统、亮色、暗色主题。

## 工作原理

NTFS 的 `$MFT`（Master File Table）记录了卷上每个文件与目录的名称、父目录、大小、时间戳等元数据。WinTreeCompare 直接读取这张表，构建目录树并写入紧凑的快照文件，因此无需遍历海量文件即可获得整盘占用情况。对比时只打开两份快照的相关目录，按需读取，不会一次性载入全部数据。

## 系统要求

- Windows 10 / 11
- NTFS 文件系统（仅支持 NTFS 卷）
- **读取 `$MFT` 需要管理员权限**：程序启动时会尝试自动提升，也可以右键"以管理员身份运行"。

## 构建

需要 Go 环境（版本见 `go.mod`）：

```bash
go tool mygo build
```

构建产物位于 `build/` 目录。运行测试：

```bash
go test ./...
```

也可以直接运行：

```bash
go run .
```

## 使用

1. 选择要分析的 NTFS 盘符（或"指定任意目录…"只扫描某个子目录）。
2. 点击「扫描」，等待快照生成。
3. 「浏览」模式：在左侧选择一份快照，逐层展开查看占用。
4. 「对比」模式：分别选择基准快照与当前快照，点击「对比」查看变化。
5. 右键目录或文件可定位到资源管理器、移入回收站或彻底删除（系统文件受保护）。

## 项目结构

```
main.go                程序入口与窗口
service.go             数据层：扫描、对比、浏览、删除
settings.go            设置项与多语言文案
systemfiles.go         Windows 系统文件名与删除保护
ui.go                  界面与交互
internal/ntfs/         读取并解析 NTFS $MFT
internal/snapshot/     快照文件的读写与只读映射
internal/diff/         两份快照的逐目录对比
internal/browse/       单份快照的目录树浏览
internal/store/        快照文件的存放与管理
doc/                   文档与截图
```

## 许可证

本项目基于 [GNU General Public License v3.0](LICENSE) 开源发布。

```
Copyright (C) 2026 Leesing

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.
```

## 免责声明

本程序直接读取磁盘底层数据结构，请勿在重要数据环境中随意执行删除操作。软件按"原样"提供，不附带任何担保；使用本工具所造成的数据丢失或其他后果由使用者自行承担。
