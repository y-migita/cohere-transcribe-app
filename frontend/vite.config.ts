import { defineConfig, type Plugin } from "vite"
import react from "@vitejs/plugin-react"
import tailwindcss from "@tailwindcss/vite"

// wails dev は Vite に聞いて 404 なら Go(main.go の Handler)に回す。Vite は知らないパスにも
// index.html を返すので、Go が返す録音の音声のパスは Vite で 404 にする
const goRoutes: Plugin = {
  name: "go-routes",
  configureServer(server) {
    server.middlewares.use((req, res, next) => {
      if (req.url?.startsWith("/recording-audio")) {
        res.statusCode = 404
        res.end()
        return
      }
      next()
    })
  },
}

export default defineConfig({
  plugins: [goRoutes, react(), tailwindcss()],
})
