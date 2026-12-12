import { defineHandler } from "void/handler";

export const GET = defineHandler((c) => {
  if (c.req.path === "/api" || c.req.path.startsWith("/api/")) {
    return c.json({ error: "API route not found" }, 404);
  }

  // In development, Void passes the asset miss through to Vite's SPA handler.
  const shellURL = new URL("/index.html", c.req.url);
  return c.env.ASSETS.fetch(new Request(shellURL, c.req.raw));
});
