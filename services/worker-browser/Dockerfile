FROM node:24-trixie-slim
WORKDIR /app/services/worker-browser
COPY services/worker-browser/package.json services/worker-browser/package-lock.json ./
RUN npm ci --omit=dev --no-audit --no-fund
COPY services/worker-browser/src ./src
COPY contracts/task.schema.json contracts/result.schema.json /app/contracts/
USER node
CMD ["node", "src/main.ts"]
