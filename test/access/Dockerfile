# Disposable browser test driver for the local Compose network.
FROM node:22-alpine
RUN apk add --no-cache chromium && npm install --ignore-scripts --no-audit --no-fund --prefix /checks playwright-core@1.56.1
WORKDIR /checks
COPY monitor.mjs .
USER node
CMD ["node", "monitor.mjs"]
