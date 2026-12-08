import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import "./style.css"

async function boot() {
  // ブラウザで画面だけ確かめるとき用。URL に ?mock を付けたときだけ有効にする
  const wantMock = new URLSearchParams(location.search).has("mock")
  if (import.meta.env.DEV && wantMock && !(window as { go?: unknown }).go) {
    const { installWailsMock } = await import("./dev/mockWails")
    installWailsMock()
  }
  const { App } = await import("./App")
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <App />
    </StrictMode>
  )
}

boot().catch((e) => {
  // 画面を読み込めなかった。白い画面のままにせず理由を出す
  const root = document.getElementById("root")!
  root.textContent = `画面を読み込めませんでした: ${e instanceof Error ? e.message : String(e)}`
  root.style.padding = "24px"
})
