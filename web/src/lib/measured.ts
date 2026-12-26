/**
 * A ref that tells the page how high a bar is which stands over its end, as a length in CSS: what
 * the keyboard reaches is scrolled clear of it.
 */
export function measured(name: `--${string}`) {
  return (bar: HTMLElement | null) => {
    if (!bar) return;
    const root = document.documentElement;
    const measure = () => root.style.setProperty(name, `${bar.offsetHeight}px`);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(bar);
    return () => {
      observer.disconnect();
      root.style.removeProperty(name);
    };
  };
}
