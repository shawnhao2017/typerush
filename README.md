# TYPE RUSH

TYPE RUSH 是一个 1v1 在线重力打字游戏。玩家必须先注册或登录，选择难度进入匹配；匹配服务分配房间后，客户端使用短期 Join Token 建立 WebSocket，游戏计时、单词计划、输入判定和分数均由 Room Server 负责。

## 本地入口

本地 Kubernetes 部署完成后：

```text
http://localhost:3000  玩家客户端
http://localhost:8080  用户平台 API
http://localhost:8081  匹配服务 API
ws://localhost:8082    游戏连接网关
```

完整部署步骤见 [`k8s/local/README.md`](k8s/local/README.md)，后端接口与生产配置见 [`backend/README.md`](backend/README.md)。

## 客户端流程

```text
注册/登录 → 选择难度 → 创建匹配票据 → 获得房间凭证
         → WebSocket 连接游戏网关 → 路由到指定 Room Server
         → 双方 ready → 60 秒对局 → 结果写入 PostgreSQL
```

游戏网关只负责公开连接和房间路由，不判定游戏。玩家短暂掉线时，客户端会使用仍有效的房间凭证自动连接回 Redis 记录的原 Room Server；比赛结束后凭证会从浏览器存储中移除。

## 开发检查

```bash
npm run lint
npm test
node --test --experimental-strip-types tests/online-model.test.ts
docker build --target test -f backend/Dockerfile -t type-rush/backend-test:local .
```

## 构建云端前端镜像

前端 API 地址在构建时注入。ACK 环境应使用实际的 HTTPS 域名：

```bash
docker build -f Dockerfile.frontend \
  --build-arg NEXT_PUBLIC_PLATFORM_API_URL=https://api.example.com \
  --build-arg NEXT_PUBLIC_MATCH_API_URL=https://match.example.com \
  -t your-registry/type-rush/frontend:v1 .
```

匹配服务的 `PUBLIC_GAME_WS_URL` 应设置为公网 `wss://` 游戏网关地址。生产环境同时启用安全 Cookie，并将前端域名加入 API 与 WebSocket 的允许来源列表。
