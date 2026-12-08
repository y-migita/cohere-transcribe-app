import { cleanup } from "@testing-library/react"
import { afterEach, beforeEach, vi } from "vitest"
import { resetWails } from "./wails"

declare global {
  var __UI_SDK_STRICT__: boolean | undefined
}
globalThis.__UI_SDK_STRICT__ = true

vi.mock("../../wailsjs/go/main/App", async () => (await import("./wails")).app)
vi.mock("../../wailsjs/runtime/runtime", async () => (await import("./wails")).runtime)

// jsdom にない API(UI SDK のテスト手順どおり)
HTMLElement.prototype.showPopover = function () {}
HTMLElement.prototype.hidePopover = function () {}
Element.prototype.getAnimations = () => []
Element.prototype.scrollIntoView = function () {}
Element.prototype.checkVisibility = () => true
Element.prototype.getClientRects = () => [] as unknown as DOMRectList
document.elementFromPoint = () => null
document.elementsFromPoint = () => []
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
}
document.head.append(
  Object.assign(document.createElement("style"), {
    textContent: "[popover] { display: block !important }",
  })
)

beforeEach(resetWails)
afterEach(cleanup)
