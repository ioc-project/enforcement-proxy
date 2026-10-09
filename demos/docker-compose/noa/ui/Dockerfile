# syntax=docker/dockerfile:1.7
FROM node:20-slim AS dependencies
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci

FROM dependencies AS build
COPY . .
RUN npm run build

FROM dependencies AS test
COPY . .
RUN npm test

FROM nginx:alpine AS runtime
COPY --from=build /app/dist /usr/share/nginx/html
COPY default.conf /etc/nginx/templates/default.conf.template
EXPOSE 80
