// errors.js — 带 HTTP 状态码的领域错误。
// 路由/存储层抛出 HttpError，server 统一转成 {error: "..."} 的 JSON。

export class HttpError extends Error {
  constructor(status, message) {
    super(message);
    this.name = 'HttpError';
    this.status = status;
  }
}

export const badRequest = (message) => new HttpError(400, message);

export const notFound = (message) => new HttpError(404, message);
