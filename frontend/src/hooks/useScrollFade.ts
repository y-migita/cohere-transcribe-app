import { useCallback } from "react"

// useScrollFade は、スクロールする箱の上下に続きがあるかどうかを data-fade-top / data-fade-bottom に書きます。
// .scroll-fade(style.css)と組み合わせて、続きがある側だけ端を薄くし、中身がバスッと切れて見えないようにします。
export function useScrollFade<T extends HTMLElement>() {
  return useCallback((el: T | null) => {
    if (!el) return
    const update = () => {
      el.dataset.fadeTop = String(el.scrollTop > 1)
      el.dataset.fadeBottom = String(el.scrollTop + el.clientHeight < el.scrollHeight - 1)
    }
    update()
    el.addEventListener("scroll", update, { passive: true })
    // 箱の大きさや中身(ダウンロードの進み具合、話者分離のオンオフなど)が変わったときも測り直す
    const resize = new ResizeObserver(update)
    resize.observe(el)
    const observeChildren = () => {
      for (const child of el.children) resize.observe(child)
    }
    observeChildren()
    const mutation = new MutationObserver(() => {
      observeChildren()
      update()
    })
    mutation.observe(el, { childList: true })
    return () => {
      el.removeEventListener("scroll", update)
      resize.disconnect()
      mutation.disconnect()
    }
  }, [])
}
