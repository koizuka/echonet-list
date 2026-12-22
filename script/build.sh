#!/bin/bash

set -e

# Colors for output
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m' # No Color

# Parse arguments
TARGET="${1:-all}"

case "$TARGET" in
    server|web|web-ui|all)
        ;;
    *)
        echo -e "${RED}Usage: $0 [server|web|web-ui|all]${NC}"
        echo "  server  - Build Go server only"
        echo "  web     - Build Web UI only"
        echo "  web-ui  - Build Web UI only (alias for web)"
        echo "  all     - Build both (default)"
        exit 1
        ;;
esac

echo -e "${YELLOW}Building ECHONET Lite Controller ($TARGET)...${NC}"

# Get the script directory
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

cd "$PROJECT_ROOT"

# npm があり、node が web/package.json の engines.node（">=X.Y.Z" 形式）を満たすか
node_is_usable() {
    command -v npm >/dev/null 2>&1 && node -e '
        var min = require("./web/package.json").engines.node.match(/\d+/g).map(Number);
        var cur = process.versions.node.split(".").map(Number);
        for (var i = 0; i < 3; i++) if (cur[i] !== min[i]) process.exit(cur[i] > min[i] ? 0 : 1);
    ' >/dev/null 2>&1
}

# nvm は通常 .bashrc で読み込まれるため、SSH 経由のコマンド実行や systemd timer では
# npm が PATH に入らない。使える Node.js がないときだけ nvm から読み込む
ensure_node() {
    if node_is_usable; then
        return
    fi
    local dir
    for dir in "${NVM_DIR:-}" "${XDG_CONFIG_HOME:+$XDG_CONFIG_HOME/nvm}" "$HOME/.nvm"; do
        if [[ -n "$dir" && -s "$dir/nvm.sh" ]]; then
            # nvm は set -e を想定していないので、読み込む間だけ無効にする
            # （macOS の bash 3.2 では「. file || true」でも set -e が効いてしまう）
            set +e
            # shellcheck source=/dev/null
            . "$dir/nvm.sh"
            set -e
            break
        fi
    done
    if ! node_is_usable; then
        echo -e "${RED}Web UI のビルドに使える Node.js / npm が見つかりません (node: $(node -v 2>/dev/null || echo なし))${NC}" >&2
        echo "web/package.json の engines.node を満たす Node.js をインストールするか、PATH を確認してください" >&2
        exit 1
    fi
    echo "Using Node.js $(node -v)"
}

# Build server
if [[ "$TARGET" == "server" || "$TARGET" == "all" ]]; then
    echo -e "\n${GREEN}Building Go server...${NC}"
    go build
    echo -e "Server binary: ${PROJECT_ROOT}/echonet-list"
fi

# Build web UI
if [[ "$TARGET" == "web" || "$TARGET" == "web-ui" || "$TARGET" == "all" ]]; then
    echo -e "\n${GREEN}Building Web UI...${NC}"
    ensure_node
    cd web
    npm ci
    npm run build
    echo -e "Web UI bundle: ${PROJECT_ROOT}/web/bundle/"
fi

echo -e "\n${GREEN}Build completed successfully!${NC}"