# Go 读书服务 · 对接契约

Go 后端只做**书籍数据与阅读能力服务**，客户端负责所有界面。目前同时支持四条契约线，互不干扰：

| 契约 | 消费者 | 鉴权 | 说明 |
|---|---|---|---|
| `/api/*`（Talebook 原生） | 官方 Nuxt 前端、`talebook-android`、`talebook/moke` | Cookie `talebook_session` | 单对象 JSON 书库（Nuxt 可 opt-in NDJSON）、登录、验证码探测、书架、文件 Range 直链 |
| `/v1/*` | 自研社区（Flutter + Go） | HS256 JWT / API Key | 稳定 ID、纯文本章节、进度同步、Webhook 事件 |
| `/read/resource/*` + `reader-bootstrap` | Moke 的 readest-reader 在线阅读 | Cookie | `talebook.reader.bootstrap.v1` 授权资源 + 严格 Range 预检 |
| `/api/book/{id}/progress` | Moke 阅读器进度回传 | Cookie | `moke.readest.progress.v1` 完整 payload 持久化 |

**参考客户端**：`yangjian1412/talebook-android`（Kotlin + Jetpack Compose + Readium 3.1.2）与 `talebook/moke`（Next.js + React + Tauri，跨平台客户端）。前者把书库下载到本地用 Readium 渲染，后者通过 readest-reader 按需读取字节，因此 `/api` 契约必须同时覆盖登录、书籍文件直链与**带 ETag/Range 的授权在线资源**。源码已分别克隆到 `.local/talebook-android-src/` 与 `.local/moke-src/` 供查证。

## 环境配置

启动脚本 `start.sh` 会读取以下环境变量：

| 变量 | 默认值 | 用途 |
|---|---|---|
| `TALEBOOK_JWT_SECRET` | `community-shared-secret-2026` | 与社区后端**共享的 HS256 签名密钥**，用于校验用户身份 |
| `TALEBOOK_API_KEY` | `svc-key-abc123` | 服务端到服务端接口（Webhook 注册）的密钥 |
| `TALEBOOK_CORS_ORIGINS` | `*` | 允许的来源，多个用逗号分隔 |
| `TALEBOOK_STATE_FILE` | `./talebook-state.json` | 进度/书架/Webhook 与**持久书籍 ID 映射**的持久化文件 |
| `TALEBOOK_ACCESS_PASSWORD` | 空 | 可选；设置后 `/api/user/sign_in` 会校验密码，未设置则允许游客登录 |

生产环境务必替换前两项默认值。**不要删除 `TALEBOOK_STATE_FILE` 指向的文件**——它保存了书籍 ID 分配，删掉会导致已分享的书卡与书架关联错乱。

## 鉴权模型

- **用户级接口**：社区后端在用户登录后签发 HS256 JWT（`sub` = 社区用户 ID，`exp` = 过期时间），Flutter 客户端在请求头带 `Authorization: Bearer <token>`。Go 服务只校验签名，不访问社区数据库。
- **服务级接口**：社区后端调用时带 `X-API-Key`，用于注册/删除 Webhook。
- **公开接口**：列表、详情、封面、章节、正文、排行榜无需鉴权。

## API 清单

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/v1/books?q=&page=&size=` | 书库/搜索，返回 `items[{stable_id,title,author,cover,format,chapter_count}]` |
| GET | `/v1/books/{sid}` | 书籍详情 |
| GET | `/v1/books/{sid}/cover` | 封面图片流，可直接给 `Image.network` |
| GET | `/v1/books/{sid}/chapters` | 章节目录 `[{index,title,chars}]` |
| GET | `/v1/books/{sid}/content?chapter=N` | **纯文本**章节正文 + prev/next/total |
| GET | `/v1/books/{sid}/raw` | 原始 EPUB/TXT 文件流 |
| GET | `/v1/me` | 需 JWT：我的进度 + 书架 |
| GET/POST | `/v1/books/{sid}/progress` | 需 JWT：读/写阅读进度 `{chapter,offset,percent,status}` |
| POST/DELETE | `/v1/me/shelf/{sid}` | 需 JWT：加/出书架 |
| GET | `/v1/leaderboard` | 社区阅读榜（按平均进度排序） |
| GET/POST/DELETE | `/v1/hooks` | 需 API Key：管理事件 Webhook |

所有成功响应 `{"err":"ok", ...}`，失败为非 2xx + `{"err":"<code>","msg":"..."}`。

## Webhook（事件通道 → 社区动态）

社区后端注册接收地址后，以下事件会以 POST JSON 推送：

- `progress` —— 阅读进度更新
- `finished` —— 读完一本书
- `shelf` —— 加入/移出书架

事件体：
```json
{
  "type": "finished",
  "user_id": "community-user-1001",
  "book_id": "9e76f76fb534347e",
  "data": {"title": "Go 语言改造验证之书"},
  "timestamp": "2026-12-01T03:53:34Z"
}
```

请求头 `X-Talebook-Event` 标明事件类型；若注册时给了 `secret`，则带 `X-Talebook-Signature: sha256=<HMAC>`，社区后端应校验后使用。社区收到 `finished` 可生成"某某读完了《某某》"动态；收到 `progress` 可更新书架卡片进度条。

注册示例（社区后端执行）：
```bash
curl -X POST -H "X-API-Key: svc-key-abc123" -H "Content-Type: application/json" \
  -d '{"url":"https://community.example.com/api/hooks/talebook","events":["progress","finished","shelf"],"secret":"your-hook-secret"}' \
  http://127.0.0.1:8081/v1/hooks
```

## Flutter 侧

`flutter_integration/book_api.dart` 封装了全部接口，`reader_page.dart` 是一个原生阅读页示例：章节目录走 Drawer，正文用 `SelectableText` 渲染，翻页自动同步进度。**没有 WebView**。Flutter 侧只需在 pubspec.yaml 加 `http` 依赖，并把社区登录后拿到的 token 传给 `BookService(communityToken: ...)`。

## 安卓客户端（talebook-android）对接

在 App 的服务器地址里填 `http://<主机IP>:8081`（根地址，**不带 `/api`、不带尾斜杠**；App 已允许明文 HTTP）。

已按客户端实际调用链补齐的 `/api` 接口：

| 方法 | 路径 | 要点 |
|---|---|---|
| POST | `/api/user/sign_in` | `application/x-www-form-urlencoded`，`username` 会被转小写；空账号=游客，必须返回 `err:"ok"` + `Set-Cookie`；冷启动会重放，需幂等 |
| GET | `/api/captcha/config` | 返回 `config.enabled=false`，否则登录页会等 15s 连接超时 |
| POST | `/api/welcome` | 私人模式站点解锁，返回 `err:"free"` |
| GET | `/api/user/sign_out` | 清 Cookie |
| GET | `/api/index` | `random_books` / `new_books` |
| GET | `/api/library` | **默认返回单对象 JSON** `{"err":"ok","books":[],"total":n}`（Moke / 安卓 / 社区）；仅当 `format=ndjson`、`stream=1` 或 `Accept: application/x-ndjson` 时返回 Nuxt 流式 NDJSON。支持 `name` / `tag` / `format` 筛选 |
| GET | `/api/book/{id}` | `book.files[].href` 给出文件直链 |
| GET | `/api/book/{id}.{epub\|txt\|pdf}` | **Readium 流式阅读命脉**：支持 Range → `206` + `Content-Range` + `Accept-Ranges` + `ETag`；Content-Type 必须是 `application/epub+zip` / `application/octet-stream`，绝不能是 `text/html` |
| GET | `/api/reading`、`/api/shelf` | 按 Cookie 用户返回书籍列表 |
| GET | `/api/book/{id}/readstate` | `book.state`，失败静默降级 |
| POST | `/api/book/{id}/shelf` | **JSON body** `{"shelf":true}`，与 `/v1` 书架共用同一份状态 |
| GET | `/api/search?name=`、`/api/recent`、`/api/hot` | 列表 |
| GET | `/get/cover/{id}.jpg`、`/get/thumb_60x80/{id}.jpg` | 封面，走 Cookie；EPUB 内嵌 JPEG/PNG/GIF/WebP 原样返回，缺失封面或 SVG 封面返回纯 Go 生成的 PNG 占位图（WebView2 对 SVG Blob URL 支持不稳） |

客户端的阅读进度、书签、笔记全部存本地 Room，**没有进度上报接口**；书架状态与 `/v1` 共用，因此安卓端加入的书在社区 Flutter 端也能看到。

## Moke 客户端（talebook/moke）对接

Moke 是 Talebook 官方组织下的开源客户端（Next.js + React + Tauri，v1.6.0），提供 Windows / macOS / Linux / Android / iOS / OpenHarmony 安装包；书库与账号仍由服务端提供。在「连接服务器」里填 `http://<主机IP>:8081`（根地址，不带 `/api`）。

### 在线阅读的严格契约

Moke **不会**直接打开 `/api/book/{id}.epub`，而是走一套授权资源流程；任何一步不合规都会拒绝在线阅读并提示改为「下载后阅读」：

1. `GET /api/book/{id}/reader-bootstrap?engine=readest` → 必须返回 `application/json`、`err:"ok"`、`schema:"talebook.reader.bootstrap.v1"`、`engine:"readest"`、`book.format:"epub"`、`book.revision` 仅含安全字符，且 `resource.url` 必须是同源绝对路径 `/read/resource/{id}.epub?revision=<与 book.revision 完全一致>`（只能有 `revision` 这一个 query 参数）、`resource.kind:"authorized-epub-url"`、`mime:"application/epub+zip"`、`range:true`。
2. `HEAD /read/resource/{id}.epub?revision=...` → `200`、`Content-Length > 0`、合法 `ETag`、`Content-Encoding` 为空或 `identity`、`Content-Type` 为 `application/epub+zip`；禁止重定向。
3. `GET Range: bytes=0-0` → 必须 `206`，`Content-Range` 精确匹配 `bytes 0-0/<总大小>`，`Content-Length: 1`，正文恰好 1 字节，且 `ETag` 与 HEAD 一致。之后每个分片请求同样必须 `206` + 相同 ETag + 相同总大小。
4. revision 不匹配返回 `409`；书籍不存在/非 EPUB 返回结构化错误，避免客户端把普通 404 误判为旧版服务。

降级路径：若 bootstrap 返回**无结构的 404**，Moke 会回退到固定 `/api/book/{id}.epub` 并同样要求真实 206，因此该直链也保留了完整的 Range/ETag 支持。

### TXT 原生阅读页

Moke 自带的 Readest 只接受 EPUB，TXT 详情页原本会显示「当前书籍格式暂不支持在线阅读」。本项目在 Moke 中增加了自研 TXT 阅读页（`/txt-read?id=<数字ID>`），带章节目录、字号调节、键盘翻章和进度回传，不依赖 Readest。Go 后端提供两个新接口：

| 方法 | 端点 | 返回 |
|---|---|---|
| GET | `/api/book/{id}/txt/chapters` | `chapters[{index,title,chars}]`、`encoding`、`total` |
| GET | `/api/book/{id}/txt/content?chapter=N` | `chapter`、`title`、纯文本 `text`、`prev`、`next`、`total` |

正文以 JSON 字符串返回，页面用 `pre-wrap` 渲染，避免把不可信书籍内容当 HTML 注入。章节识别支持中文「第X章/回/卷/部/篇/集」与英文 `Chapter N`；无章节标记时整本作为「正文」。编码支持 UTF-8（含 BOM）、GB18030、GBK。阅读进度仍写入 `/api/book/{id}/progress`，`location` 格式为 `txt:chapter:<N>`。

### 其余补齐项

| 端点 | 处理 |
|---|---|
| `GET/POST /api/book/{id}/progress` | 按 `moke.readest.progress.v1` 原样保存完整 payload（location / section_href / page / fraction 等），镜像一份到紧凑进度供 `readstate` 与 `/v1/leaderboard` 使用；重启后仍可读回 |
| `/api/user/info`、`/api/welcome`、`/api/captcha/*`、`sign_in/out` | 连接校验与游客登录 |
| `/api/library?start=&size=&tag=&format=` | 单对象 JSON；`tag` / `format` 筛选已实现 |
| `/api/reading/stats`、`/api/network/*`、`/api/book/{id}/annotations`、`/api/book/{id}/comic/*`、`sign_up`、`reset` | **明确返回 404 + `err:"api.not_found"`**，让 Moke 的能力探测正确判定为「不支持」，避免 UI 展示空的网络书库/标注/漫画入口 |
| 全局 CORS | 整个 mux 包了 CORS 中间件，回显 Origin + `Allow-Credentials`，Web 开发模式（跨域 `credentials: include`）可用；Tauri 打包请求不经过浏览器 CORS |

### 与 Nuxt 前端的兼容

`/api/library` 默认改为单对象 JSON 后，官方 Nuxt 的流式书库页需要显式声明格式。已在 `app/plugins/talebook.js` 的 `backend_stream` 里补上 `headers: { Accept: 'application/x-ndjson' }`，并让 Go 后端同时识别 URL 里原有的 `stream=1`。这样 Nuxt 连 Go 后端时行为不变，Moke/安卓/社区拿到的是单对象 JSON。该改动向后兼容官方 Python 后端（本来就返回 NDJSON）。

### 验证命令

```bash
B=http://127.0.0.1:8081
REV=$(curl -s "$B/api/book/2/reader-bootstrap?engine=readest" | grep -o '"revision":"[0-9]*"' | head -1 | cut -d'"' -f4)
U="$B/read/resource/2.epub?revision=$REV"
curl -I -H 'Accept-Encoding: identity' "$U"                       # 200 + ETag + Content-Length
curl -i -H 'Range: bytes=0-0' "$U"                                # 206 + Content-Range + 1 字节
curl -s "$B/api/library?start=0&size=20"                          # 单对象 JSON
curl -s "$B/api/book/2/progress"                                  # {"err":"ok","progress":...}
curl -s -o /dev/null -w '%{http_code}' "$B/api/network/sources"   # 404
```

**已知边界**：未做 Android 真机 / Tauri 桌面端实机验证（按源码契约做的 HTTP 级回归）；不支持 MOBI/AZW3、漫画（CBZ/CBR）、网络书库、标注与注册；`TALEBOOK_ACCESS_PASSWORD` 未设置时为游客模式，生产需配置并前置网关。

## 关键设计点

1. **持久 ID**：数字 `id` 与 `stable_id` 都由**文件内容 SHA256 指纹**决定，映射持久化在 `talebook-state.json`。文件改名、移动、增删其它书都不会改变已有书的 ID；历史路径哈希会累积为别名，已发出的旧书卡链接继续可解析。
2. **EPUB 原生阅读**：Go 按 OPF spine 顺序抽取 XHTML 正文为纯文本，Flutter 原生 Widget 渲染，绕开 Readest/WebView。TXT 走同一套章节接口（自动识别 UTF-8/GB18030）。
3. **身份不互通数据库**：Go 服务只校验 JWT 签名，用户 ID 来自社区的 `sub`，进度/书架按此 ID 隔离，无需两边同步用户表。
4. **事件单向出站**：Go 服务只推送事件给社区，不反向依赖社区接口；社区动态由社区自己生成。

## Linux 部署

`dist/linux/` 下是交叉编译产物：`talebook-go-amd64`（x86-64）与 `talebook-go-arm64`（ARM64）。两者均为 `CGO_ENABLED=0` 的**纯静态 ELF**，无 PT_INTERP / PT_DYNAMIC，不依赖 glibc，可直接丢到任意对应架构的 Linux 上运行。

### 一键部署（推荐）

把 `dist/linux/` 整个目录上传到服务器，在该目录下执行：

```bash
sudo bash deploy.sh /path/to/books
```

脚本自动完成：识别 CPU 架构选二进制 → 创建 `talebook` 系统用户 → 生成随机 JWT Secret / API Key / 访问密码（写入 `talebook-go.env`，权限 0640，重跑不覆盖）→ 复制书籍 → 安装 systemd 服务 → 放行 ufw / firewalld 端口 → 启动并做 HTTP 健康检查，最后打印客户端地址和访问密码。

可选项：`--port 8081`、`--install-dir /opt/talebook`、`--user talebook`、`--force-books`（覆盖同名书）、`--no-firewall`。脚本幂等，重复执行只更新二进制与服务配置，不会重置密钥或覆盖已有书籍。

### 手动部署（amd64）

```bash
sudo useradd -r -s /usr/sbin/nologin talebook
sudo mkdir -p /opt/talebook/books
sudo cp talebook-go-amd64 /opt/talebook/talebook-go
sudo cp talebook-go.service /etc/systemd/system/talebook-go.service
sudo cp -r /path/to/epub/txt /opt/talebook/books/
sudo chown -R talebook:talebook /opt/talebook
sudo systemctl daemon-reload
sudo systemctl enable --now talebook-go
curl http://127.0.0.1:8081/api/user/info
```

关键点：

- `-books` 或 `TALEBOOK_GO_BOOKS` 指定书库目录；`talebook-state.json` 默认写在书库目录的**上级**，也可用 `TALEBOOK_STATE_FILE` 显式指定，进程需对该文件有写权限。
- `-addr=0.0.0.0:8081` 监听全部网卡，默认 `:8081` 等价于 `0.0.0.0:8081`。
- 生产务必设置 `TALEBOOK_ACCESS_PASSWORD`、`TALEBOOK_JWT_SECRET`、`TALEBOOK_API_KEY`；`TALEBOOK_CORS_ORIGINS` 可限制跨域来源，默认放行全部。
- 公网暴露时在上层加 TLS 反向代理（Nginx/Caddy）；本服务自身只提供 HTTP。
- ARM64 机器把二进制换成 `talebook-go-arm64` 即可，service 文件不用改。

## 验收状态

- `/v1` 社区 API：列表/详情/封面/章节/正文/JWT 鉴权/进度写入/书架/排行榜/Webhook 送达全部通过；无 token 或过期 token 返回 401。
- `/api` 安卓契约：登录+Set-Cookie、验证码探测、首页、书库、详情、书架、阅读状态、搜索、封面、完整文件下载（`200`，zip magic `50 4b 03 04`）、Range 流式阅读（`206 application/epub+zip`）全部通过。
- 旧 Nuxt 契约：`/api/index` 仍返回 JSON；`/api/library` 在 `stream=1` 或 `Accept: application/x-ndjson` 时仍返回 `application/x-ndjson`。
- Moke 契约：bootstrap 字段校验、HEAD 元数据、`Range: bytes=0-0` 精确 206、后续分片 206、revision 409、legacy 直链 206、进度 GET/POST/重启持久化、能力探测 404、CORS 预检、书库单对象 JSON 与 tag/format 筛选全部通过（`go build` + `go vet` 通过）。
- 持久 ID：文件改名后数字 ID 与 stable_id 不变；新增书分配新 ID 且不影响既有书；上一轮的三个旧 stable_id 迁移后仍返回 200。
- Flutter 侧 `flutter_integration/` 无本机 SDK，未做编译验证，代码按契约编写。
