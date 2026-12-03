#!/usr/bin/env bash
# Talebook-Go 一键部署脚本（Linux + systemd）
# 用法：sudo bash deploy.sh /path/to/books
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SERVICE_NAME="talebook-go"
INSTALL_DIR="/opt/talebook"
SERVICE_USER="talebook"
PORT="8081"
BOOKS_SRC="${1:-}"
FORCE_BOOKS=0
OPEN_FIREWALL=1

usage() {
  cat <<'EOF'
用法: sudo bash deploy.sh [选项] [书籍源目录]

选项:
  --books-src DIR     要安装的 EPUB/TXT 目录（也可用位置参数传入）
  --port N            监听端口，默认 8081
  --install-dir DIR   安装目录，默认 /opt/talebook
  --user NAME         运行用户，默认 talebook
  --force-books       覆盖已存在的同名书籍文件
  --no-firewall       不自动开放防火墙端口
  -h, --help          显示帮助
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --books-src) BOOKS_SRC="${2:?}"; shift 2 ;;
    --port) PORT="${2:?}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:?}"; shift 2 ;;
    --user) SERVICE_USER="${2:?}"; shift 2 ;;
    --force-books) FORCE_BOOKS=1; shift ;;
    --no-firewall) OPEN_FIREWALL=0; shift ;;
    -h|--help) usage; exit 0 ;;
    -*) echo "未知选项: $1" >&2; usage >&2; exit 1 ;;
    *) BOOKS_SRC="$1"; shift ;;
  esac
done

log()  { printf '[deploy] %s\n' "$*"; }
warn() { printf '[warn] %s\n' "$*" >&2; }
die()  { printf '[error] %s\n' "$*" >&2; exit 1; }

log "Talebook-Go 一键部署开始"
[ "$(id -u)" -eq 0 ] || die "请以 root 运行: sudo bash $0"
[ -d /run/systemd/system ] || die "此系统未运行 systemd，无法安装服务"
command -v systemctl >/dev/null || die "找不到 systemctl"

ARCH=$(uname -m)
case "$ARCH" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "不支持的 CPU 架构: $ARCH" ;;
esac
log "检测到架构: $ARCH"

BIN_SRC="$SCRIPT_DIR/talebook-go-$ARCH"
SVC_SRC="$SCRIPT_DIR/talebook-go.service"
[ -f "$BIN_SRC" ] || die "找不到二进制: $BIN_SRC"
[ -f "$SVC_SRC" ] || die "找不到服务模板: $SVC_SRC"

# 1. 系统用户
if id -u "$SERVICE_USER" >/dev/null 2>&1; then
  log "用户 $SERVICE_USER 已存在"
else
  log "创建系统用户 $SERVICE_USER"
  useradd --system --no-create-home --shell /usr/sbin/nologin "$SERVICE_USER"
fi

# 2. 目录
log "准备目录 $INSTALL_DIR/books"
mkdir -p "$INSTALL_DIR/books"

# 3. 二进制（先停服务再替换，避免 Text file busy）
if systemctl is-active --quiet "$SERVICE_NAME" 2>/dev/null; then
  log "停止现有服务以替换二进制"
  systemctl stop "$SERVICE_NAME"
fi
install -m 0755 "$BIN_SRC" "$INSTALL_DIR/talebook-go"

# 4. 密钥与环境文件（幂等：重跑保留已有密钥）
ENV_FILE="$INSTALL_DIR/talebook-go.env"
gen_secret() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 24
  else
    LC_ALL=C head -c 48 /dev/urandom | od -An -tx1 | tr -d ' \n'
  fi
}
if [ -f "$ENV_FILE" ]; then
  log "保留已有密钥文件: $ENV_FILE"
  sed -i "s|^TALEBOOK_GO_BOOKS=.*|TALEBOOK_GO_BOOKS=$INSTALL_DIR/books|" "$ENV_FILE"
  sed -i "s|^TALEBOOK_STATE_FILE=.*|TALEBOOK_STATE_FILE=$INSTALL_DIR/talebook-state.json|" "$ENV_FILE"
  if grep -q '^LISTEN_ADDR=' "$ENV_FILE"; then
    sed -i "s|^LISTEN_ADDR=.*|LISTEN_ADDR=0.0.0.0:$PORT|" "$ENV_FILE"
  else
    printf 'LISTEN_ADDR=0.0.0.0:%s\n' "$PORT" >> "$ENV_FILE"
  fi
  for k in TALEBOOK_JWT_SECRET TALEBOOK_API_KEY TALEBOOK_ACCESS_PASSWORD; do
    grep -q "^$k=" "$ENV_FILE" || printf '%s=%s\n' "$k" "$(gen_secret)" >> "$ENV_FILE"
  done
else
  log "生成随机密钥到 $ENV_FILE"
  {
    echo "# Talebook-Go 环境变量（含密钥，勿提交到版本库）"
    echo "TALEBOOK_GO_BOOKS=$INSTALL_DIR/books"
    echo "TALEBOOK_STATE_FILE=$INSTALL_DIR/talebook-state.json"
    echo "TALEBOOK_JWT_SECRET=$(gen_secret)"
    echo "TALEBOOK_API_KEY=$(gen_secret)"
    echo "TALEBOOK_ACCESS_PASSWORD=$(gen_secret)"
    echo "LISTEN_ADDR=0.0.0.0:$PORT"
  } > "$ENV_FILE"
  chmod 0600 "$ENV_FILE"
fi
chown root:"$SERVICE_USER" "$ENV_FILE"
chmod 0640 "$ENV_FILE"

# 5. 书籍
if [ -n "$BOOKS_SRC" ]; then
  [ -d "$BOOKS_SRC" ] || die "书籍源目录不存在: $BOOKS_SRC"
  log "复制书籍: $BOOKS_SRC -> $INSTALL_DIR/books"
  if [ "$FORCE_BOOKS" -eq 1 ]; then
    cp -R "$BOOKS_SRC"/. "$INSTALL_DIR/books"/
  else
    cp -Rn "$BOOKS_SRC"/. "$INSTALL_DIR/books"/
  fi
else
  warn "未指定书籍源目录，书库暂时为空（之后可手动放入 $INSTALL_DIR/books）"
fi

# 6. systemd 服务（按安装路径/用户/端口改写模板）
SVC_DST="/etc/systemd/system/$SERVICE_NAME.service"
log "安装 systemd 服务: $SVC_DST"
sed -e "s|^EnvironmentFile=.*|EnvironmentFile=$ENV_FILE|" \
    -e "s|^User=.*|User=$SERVICE_USER|" \
    -e "s|^Group=.*|Group=$SERVICE_USER|" \
    -e "s|^WorkingDirectory=.*|WorkingDirectory=$INSTALL_DIR|" \
    -e "s|^ExecStart=.*|ExecStart=$INSTALL_DIR/talebook-go -addr=\${LISTEN_ADDR}|" \
    -e "s|^ReadWritePaths=.*|ReadWritePaths=$INSTALL_DIR|" \
    "$SVC_SRC" > "$SVC_DST"
chmod 0644 "$SVC_DST"

# 7. 权限
log "设置目录权限"
chown -R "$SERVICE_USER":"$SERVICE_USER" "$INSTALL_DIR/books"
if [ -f "$INSTALL_DIR/talebook-state.json" ]; then
  chown "$SERVICE_USER":"$SERVICE_USER" "$INSTALL_DIR/talebook-state.json"
fi
chmod 0755 "$INSTALL_DIR"

# 8. 防火墙
if [ "$OPEN_FIREWALL" -eq 1 ]; then
  if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -qi '^Status: active'; then
    log "ufw 放行 $PORT/tcp"
    ufw allow "$PORT/tcp" >/dev/null 2>&1 || warn "ufw 放行失败，请手动执行: ufw allow $PORT/tcp"
  elif command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
    log "firewalld 放行 $PORT/tcp"
    firewall-cmd --permanent --add-port="$PORT/tcp" >/dev/null 2>&1 || warn "firewalld 放行失败"
    firewall-cmd --reload >/dev/null 2>&1 || true
  else
    warn "未检测到活动防火墙，请自行确保 $PORT/tcp 可达"
  fi
fi

# 9. 启动与健康检查
log "重载 systemd 并启动服务"
systemctl daemon-reload
systemctl enable "$SERVICE_NAME" >/dev/null
systemctl restart "$SERVICE_NAME"

sleep 2
if systemctl is-active --quiet "$SERVICE_NAME"; then
  log "服务状态: active"
else
  systemctl status "$SERVICE_NAME" --no-pager || true
  die "服务启动失败，查看日志: journalctl -u $SERVICE_NAME -n 50 --no-pager"
fi

if command -v curl >/dev/null 2>&1; then
  CODE=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:$PORT/api/user/info" || echo 000)
  [ "$CODE" = "200" ] && log "HTTP 健康检查通过 (200)" || die "HTTP 健康检查失败: $CODE"
fi

IP=$(hostname -I 2>/dev/null | awk '{print $1}')
[ -n "$IP" ] || IP="<服务器IP>"
PASS=$(grep '^TALEBOOK_ACCESS_PASSWORD=' "$ENV_FILE" | cut -d= -f2-)
BOOKS_N=$(find "$INSTALL_DIR/books" -maxdepth 1 -type f \( -iname '*.epub' -o -iname '*.txt' \) | wc -l)

log "部署完成"
cat <<EOF
  服务:       $SERVICE_NAME (systemd, 开机自启)
  安装目录:   $INSTALL_DIR
  书库:       $INSTALL_DIR/books ($BOOKS_N 本)
  监听:       0.0.0.0:$PORT
  客户端地址: http://$IP:$PORT
  访问密码:   $PASS
  密钥文件:   $ENV_FILE (权限 0640)

  常用命令:
    systemctl status $SERVICE_NAME
    journalctl -u $SERVICE_NAME -f
    systemctl restart $SERVICE_NAME

  公网部署请在 Nginx/Caddy 前置 TLS；本服务自身只提供 HTTP。
EOF
