import solid from "@solidjs/vite-plugin";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";
import { voidPlugin } from "void";

export default defineConfig(({ mode }) => {
  // Void's Node target builds routes separately from a client-routed SPA.
  if (mode === "storefront") {
    return { plugins: [solid(), tailwindcss()], build: { outDir: "dist/client" } };
  }
  return { plugins: [solid(), tailwindcss(), voidPlugin()] };
});
