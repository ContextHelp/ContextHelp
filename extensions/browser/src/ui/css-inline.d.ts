// A stylesheet imported as its built text, for in-page shadow roots.
declare module '*.css?inline' {
  const css: string;
  export default css;
}
