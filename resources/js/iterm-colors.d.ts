/** Reads an iTerm2 .itermcolors file into the four colors of the Custom theme, or null. */
export function parseItermColors(xml: string): { sidebar: string; selected: string; accent: string; background: string } | null;
