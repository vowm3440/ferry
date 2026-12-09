export type ComponentLoader<T> = () => T | Promise<T>;

/** 并发打开时复用正在加载的模块；只有成功的组件会缓存。 */
export function lazyComponent<T>(load: () => Promise<{ default: T }>): ComponentLoader<T> {
  let component: T | undefined;
  let request: Promise<T> | undefined;
  return () => {
    if (component !== undefined) return component;
    request ??= load()
      .then((module) => {
        component = module.default;
        return component;
      })
      .finally(() => { request = undefined; });
    return request;
  };
}
