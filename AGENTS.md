# AGENTS.md — Talebook-Go 项目交接文档

> 本文件面向接手本项目的 AI agent / 开发者。记录项目是什么、怎么跑、历史决策、当前边界与后续任务。
> 完整 API 契约见 `README.md`；历史补丁见 `patches/`；客户端集成示例见 `flutter_integration/`。
>
> **最后更新：2026-12-04**。最近一次改动（`de2557b`、`1398fb4`）为 Chord（`zhumin2/discord-like`，
> 自研 Flutter 社区）补了**章节插图**与**书库管理**，已随 Chord v1.4.2 发布；服务器部署方式见第 2 节。

## 1. 项目是什么

本仓库是从零实现的 **Talebook 兼容后端**（纯 Go，无 cgo、无 Python/Calibre/Docker 依赖），定位：

- 只服务 **EPUB / TXT** 两种格式（这是用户明确划定的范围，不要擅自扩展 MOBI/AZW3/PDF）。
- 后端只提供**书籍数据与阅读能力**，所有 UI 由客户端负责。
- 同时服务四条契约线，互不干扰，改任何一条前先确认不影响其它三条：

| 契约 | 消费者 | 鉴权 |
|---|---|---|
| `/api/*`（Talebook 原生） | 官方 Nuxt 前端、`talebook-android`、`talebook/moke` | Cookie `talebook_session` |
| `/v1/*` | 自研社区（Flutter + Go） | HS256 JWT / API Key |
| `/read/resource/*` + `reader-bootstrap` | Moke 内嵌 readest-reader 在线阅读 | Cookie + revision |
| `/api/book/{id}/progress` | Moke 阅读进度回传 | Cookie |

用户背景：自研社区是 **Flutter 前端 + Go 后端**，希望账号互通、内容关联、动态/通知、阅读器体验融合。曾评估"用 Go 重写整个 Talebook"，结论是不要全量重写，改为兼容契约的最小后端。

## 2. 快速启动

```bash
#  Windows / 本机开发
go build -o talebook-go.exe .
./talebook-go.exe --books=./books --addr=:8081

#  Linux 交叉编译（无需目标机有 Go）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o talebook-go-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64  go build -trimpath -ldflags="-s -w" -o talebook-go-arm64 .

#  Linux 服务器一键部署（源码在 deploy/，二进制先放同目录）
sudo bash deploy/deploy.sh /path/to/books
```

**与 Chord 集成时的启动方式**（推荐，书籍能力只走 `/v1`）：

```bash
# 监听仅本机 8082（默认 8081 会和 Chord 后端撞端口，而且 /v1 不做用户鉴权）
TALEBOOK_JWT_SECRET=<与 Chord 的 BOOKS_JWT_SECRET 相同>   ./talebook-go --books=/opt/talebook/books --addr=127.0.0.1:8082
```

Chord 侧在 `/opt/chord/server/.env` 配 `BOOKS_BASE=http://127.0.0.1:8082`、
`BOOKS_JWT_SECRET`（与上面相同）、`BOOKS_OWNER`（服主用户名），重启 `chord-server` 后
左侧栏出现「阅读」。**替换二进制时不要重跑 `deploy.sh`**：它会把 `LISTEN_ADDR` 改回
`0.0.0.0:8081`；正确做法是 `systemctl stop talebook-go` → 覆盖 `/opt/talebook/talebook-go`
→ `systemctl start talebook-go`。

环境变量（详见 README.md）：

- `TALEBOOK_JWT_SECRET`：与社区共享的 HS256 密钥
- `TALEBOOK_API_KEY`：服务端 Webhook 注册密钥
- `TALEBOOK_CORS_ORIGINS`：默认 `*`
- `TALEBOOK_STATE_FILE`：进度/书架/持久 ID 的 JSON 文件，**绝不能删除**
- `TALEBOOK_ACCESS_PASSWORD`：访问密码，不设则是游客模式

**关键约束**：`talebook-state.json` 保存了书籍 ID 分配映射。删除它会导致已分享书卡和书架关联错乱。文件改名/新增书都不应改变已有 book id。

## 3. 源码地图

| 文件 | 职责 |
|---|---|
| `main.go` | 路由注册、启动、封面写出、用户信息、NDJSON/JSON 分流入口 |
| `store.go` | 扫描书库目录建内存索引，书籍元数据模型 |
| `epub.go` | OPF 解析、元数据、封面提取（用 `io.ReadAll` 完整读 ZIP 条目） |
| `epub_chapters.go` | 按 OPF spine 顺序抽取 XHTML：`htmlToBlocks` 输出「文字段 / 插图」块序列（图片按章节路径解析），同时保留纯文本 `Text` 兼容老客户端 |
| `txt.go` | TXT 编码检测（UTF-8/BOM/GB18030/GBK）与章节切分 |
| `txt_reader.go` | Moke TXT 原生阅读页用的章节列表 + 按章取正文接口 |
| `identity.go` | JWT 校验、API Key、CORS、稳定 ID 生成 |
| `state.go` | 按用户 ID 隔离的进度/书架 JSON 持久化 + 出站 Webhook（HMAC 签名） |
| `persist_id.go` | 持久 ID：内容指纹 → 数字 id + stable_id + 历史别名 |
| `api_v1.go` | 社区 `/v1` 接口实现 |
| `compat_api.go` | Talebook `/api` 契约：登录、验证码探测、书架、阅读状态、文件直链、格式分流 |
| `moke_progress.go` | `moke.readest.progress.v1` 完整 payload 持久化 |
| `cover.go` | 纯 Go PNG 占位封面（当 EPUB 无封面或封面是 SVG 时） |
| `library_admin.go` | 书库管理：`/v1/books/import`（multipart 上传）、`/v1/books/{sid}/delete`、`/v1/books/rescan`；文件名清洗、同名另存、EPUB zip 头校验 |
| `epub_blocks_test.go` / `library_admin_test.go` | 块顺序与图片路径解析、资产路径白名单、导入校验/同名另存/删除、文件名清洗 |

## 4. 历史决策与原因（按时间线）

1. **原始 Talebook 在 Windows 本机无法原生跑**（2026-11-29/30）：官方依赖 Calibre/Docker。用 Calibre Portable 8.5.0 + `calibre-debug.exe` 包装 + `fcntl`/`os.fchmod` 垫片跑通了真实 Python 后端；修复了安装向导 `$t` ReferenceError 与硬编码 Linux DB 路径。这些改动留在原仓库 `.local/`，**不在本仓库**。结论：Windows 原生部署是实验性的，生产走 Go 后端。
2. **不重写整个 Talebook**（2026-12-01）：分析发现 40% 后端代码受 Calibre 约束（书库数据层、Metadata 双写、格式转换）。改为按契约实现最小 Go 后端，先只支持 EPUB/TXT。
3. **社区场景不需要 WebView**（2026-12-01）：Go 直接把 EPUB 按 spine 抽成纯文本章节，Flutter 原生 Widget 渲染；不做 iframe 嵌入。
4. **安卓端逼出契约细化**（2026-12-02）：`talebook-android` 需要普通 JSON、数字 id、幂等登录、验证码探测响应、Range 206。`/api/library` 曾按 UA 分流，后来改为默认单对象 JSON + 显式 opt-in NDJSON（见下）。
5. **持久 ID**（2026-12-02）：id 由文件内容 SHA256 指纹决定，别名表兼容历史路径哈希。这是一次性迁移，已固化，不要重写。
6. **Moke 契约**（2026-12-02）：readest-reader 对在线资源要求极严（HEAD 200 + ETag + Content-Length + epub MIME，Range 206 + 精确 Content-Range，revision 409）。原有实现已满足；补了进度接口、unsupportedAPI 404、CORS。
7. **书库格式分流定案**（2026-12-02）：`/api/library` 默认返回**单对象 JSON**（Moke/安卓/社区需要），只在 `format=ndjson` / `stream=1` / `Accept: application/x-ndjson` 时返回 NDJSON（官方 Nuxt 前端需要）。官方前端靠 `app/plugins/talebook.js` 加 Accept 头适配，补丁在 `patches/talebook-nuxt.patch`。
8. **Moke 原生 TXT 阅读页**（2026-12-02）：Moke 内嵌 Readest 硬编码只认 EPUB。给 Moke 新增 `/txt-read` 页面，Go 后端补 `/txt/chapters` 与 `/txt/content`；补丁在 `patches/moke-txt-reader.patch` + `patches/moke-txt-read-page.tsx`。
9. **封面破损最终定位**（2026-12-02）：用户真实书库的 28 本 EPUB 内部**根本没有封面图片**，后端返回 SVG 占位图，WebView2 对 SVG Blob URL 渲染不稳 → 破图。改为纯 Go 生成 PNG 占位封面（`cover.go`）。曾有另一次修复是 `readEPUBFile` 单次 `Read` 截断图片，已改 `io.ReadAll`，两者都已落地。
10. **监听地址与 Linux 部署**（2026-12-02/03）：默认 `-addr :8081` 在 Go 里等价 `0.0.0.0:8081`。交叉编译 amd64/arm64 纯静态 ELF；写了幂等一键部署脚本（`deploy/deploy.sh`）。
11. **章节正文被截断**（2026-12-03，`cabf75c`）：`epub_chapters.go` 对 zip 条目只 `Read` 了一次，
    `UncompressedSize64` 大于 32KB 时只拿回第一段，实测某书 63 章里 **14 章**正文卡在约 1 万字、
    实际有 6 万字。改成 `io.ReadAll`（封面曾踩过同一个坑）。同一次提交还做了：
    去掉正文开头与章节名重复的标题（63 章里 35 章有重复 → 0）；章节数缓存（按路径+mtime+size，
    `/v1/books` 列表 30~76ms → 1~2ms）。
12. **章节插图丢失**（2026-12-04，`de2557b`）：原来 `htmlToText` 把 `<img>` 直接剥掉，客户端拿到的
    正文里没有任何图片信息。现在 `htmlToBlocks` 先把 `<img>` 换成独占一行的哨兵标记（0x00 前缀 + 图片序号），
    走完原清洗流程后按行还原成 `blocks`（`text` / `image`，image 带 EPUB 内 `src` 与 `alt`），
    `text` 字段继续返回纯文字兼容老客户端；新增 `GET /v1/books/{sid}/asset?path=` 从 ZIP 里按
    精确路径取图（只放行图片扩展名、拒绝 `..` 与绝对路径）。图片 `src` 按章节所在目录解析
    （允许 `../`，但不能跳出 ZIP 根）。
13. **书库管理**（2026-12-04，`1398fb4`）：新增 `POST /v1/books/import`（multipart，只收
    `.epub`/`.txt`，EPUB 校验 zip 头，单本 ≤200MB，同名自动改名 `name-1.epub`）、
    `DELETE /v1/books/{sid}/delete`、`POST /v1/books/rescan`。三者都落到文件系统再 `store.Scan()`；
    `Scan` 改为**先建新表再整体替换**，扫描期间读到的仍是旧表。
    同时修掉 `parseTXT` 从不关闭文件句柄的问题（Windows 上导致 TXT 书删不掉、每次扫描泄漏句柄）。
14. **Chord v1.4.2 发布**（2026-12-04）：上面的改动随 Chord v1.4.2 发布；服务器替换用的静态
    二进制由本机交叉编译（`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`，约 8.3MB）。

## 5. 当前边界（不要假装已解决）

- 只支持 EPUB/TXT；MOBI/AZW3 未实现；安卓端请求 `/get/extract/{id}/` 时返回兜底空响应。
- 章节插图只取 `<img src>`（SVG 包 `<image xlink:href>` 的封面页不处理）；`<img>` 指向的文件必须
  真实存在于 ZIP 里、扩展名在白名单内，否则该图被跳过（正文照常）。
- 书库管理只能上传/删除/重扫，**不能编辑书名/作者**；删除是物理删除文件，没有回收站。
- 未做 Android 真机 / Tauri GUI 真机验证；所有客户端验证都是 HTTP 级契约回归 + 构建级验证。
- Flutter 侧 `flutter_integration/` 本机无 SDK，代码按契约编写，未编译验证。
- 漫画（CBZ/CBR）、网络书库、标注、注册、`/api/reading/stats` 等明确返回 404 `api.not_found`，避免能力探测误判。
- 生产环境如暴露公网，前置 Nginx/Caddy 做 TLS；本服务自身只提供 HTTP。
- Linux 二进制未做实机运行测试（本机 WSL 被沙箱策略禁用）；只做了交叉编译、ELF 结构检查、静态分析。

## 6. 验证方法（改代码后必跑）

```bash
#  基础编译检查
go build -o talebook-go.exe . && go vet ./...

#  启动服务
./talebook-go.exe --books=./books --addr=:8081

#  四条线冒烟（B=http://127.0.0.1:8081）
curl -s "$B/api/user/info"                                  # 单对象 JSON
curl -s "$B/api/library?size=20"                            # 默认单对象 JSON，含 books[]
curl -s "$B/api/library?stream=1"                           # NDJSON（Nuxt）
curl -s "$B/api/book/2/reader-bootstrap?engine=readest"     # bootstrap 契约
curl -s -I -H 'Accept-Encoding: identity' "$B/read/resource/2.epub?revision=<从上一步取>"  # HEAD 200 + ETag
curl -s -i -H 'Range: bytes=0-0' "$B/read/resource/2.epub?revision=<同上>"                # 206 + 1 字节
curl -s "$B/api/book/2/progress"                            # Moke 进度可读回
curl -s "$B/api/book/1/txt/chapters"                        # TXT 章节
curl -s "$B/api/book/1/txt/content?chapter=0"               # TXT 正文
curl -s "$B/v1/books?page=1&size=10"                        # 社区列表（items）
curl -s "$B/v1/books/<sid>/content?chapter=0"               # blocks（text/image）
curl -s "$B/v1/books/<sid>/asset?path=EPUB/images/a.jpg" -o /tmp/a.jpg   # 章节插图（图片 MIME）
# 书库管理（需要 JWT：与 Chord 集成的 /v1 不做鉴权，直接调即可；不要在生产用游客模式）
curl -s -X POST "$B/v1/books/import" -F "file=@./book.epub"  # 导入
curl -s -X POST "$B/v1/books/rescan"                        # 重新扫描
curl -s -X DELETE "$B/v1/books/<sid>/delete"                 # 删除
curl -s "$B/get/cover/1.jpg" -o /tmp/c.jpg                  # PNG magic 89 50 4e 47
```

回归重点：改 `compat_api.go` 后必须同时验证 Nuxt（NDJSON opt-in）、安卓（`?format=json`）、Moke（默认 JSON）；改 `persist_id.go` 后必须验证文件改名后 id 不漂移、旧 stable_id 仍可解析。

## 7. 补丁文件的使用

- `patches/talebook-nuxt.patch`：针对官方 `talebook/talebook`（提交 `4bb05c5`），修安装向导卡死 + 给 `backend_stream` 加 NDJSON Accept 头。
- `patches/moke-txt-reader.patch` 与 `patches/moke-txt-read-page.tsx`：针对 `talebook/moke`（main 分支，约 2026-12 状态），新增原生 TXT 阅读页。应用补丁后需 `pnpm build` + `pnpm build:reader` + `pnpm copy:reader` 重建前端产物，再用 Tauri 编译。
- 客户端源码不在本仓库（体积过大且是第三方）。需要查证时重新克隆：
  - `gh-proxy` 镜像：`git -c 'url.https://gh-proxy.com/https://github.com/'.insteadOf=https://github.com/ clone ...`
  - `talebook-android` → 查 `TalebookApi.kt`
  - `talebook/moke` → 查 `src/lib/online-reading.ts`、`docs/reader-development.md`、子模块 `readest/docs/MOKE_CONTRACT.md`

## 8. 接手建议（下一步可做的事）

1. 若用户要扩格式：优先评估 MOBI/AZW3（纯 Go 解析库缺失，可能需外挂 calibre/ebook-convert 或放弃）。
2. 若用户要真机验证：需要 Android SDK / Tauri GUI 环境；当前只是契约级验证。
3. 若用户要生产化：补 HTTPS、限流、API Key 轮换、access password 强制校验；当前游客模式是为了方便测试。
4. 若 Moke 升级：重新拉源码对照 `online-reading.ts` 与契约文档，重点复查 HEAD/Range/ETag 流程。
5. **本项目当前的主要消费方是 Chord**（`zhumin2/discord-like`，Flutter + Go 社区）：它经 `/api/books/*`
   反代本服务的 `/v1/*`，只对服主开放，读不到正文会直接反映在 Chord 的阅读页上。改 `/v1` 的
   `content`/`blocks`/`asset` 形状前先看 `<Chord>/client/lib/books/book_models.dart` 与
   `reader_screen._buildItems`；Chord 端到端回归是 `<Chord>/scripts/guitest/books_e2e.mjs`。
6. 书库管理的三个接口目前信任调用方（`/v1` 本身不做用户鉴权），只能部署在 127.0.0.1 由
   Chord 反代；**不要直接暴露到公网**。

## 9. 项目来源

- 原始 Talebook：`https://github.com/talebook/talebook`（官方仓库，本仓库不 fork 它）
- 参考客户端：`https://github.com/yangjian1412/talebook-android`、`https://github.com/talebook/moke`
- 本仓库由 zhumin2 维护，是二次开发成果的独立交付仓库。
- 与 Chord 的集成是「Chord 后端反代 `/v1`」：talebook-go 监听 `127.0.0.1:8082`（默认 8081 会与
  Chord 端口冲突），两边只共享一个 JWT secret（`TALEBOOK_JWT_SECRET` = Chord 的
  `BOOKS_JWT_SECRET`），密钥不下发客户端。Chord 侧的交接文档是 `<Chord>/AGENTS.md` 的阶段 18–21。
