import type { ITheme } from '@xterm/xterm';
import type { ThemeMode } from '../../state/theme';

/** ANSI colors chosen for legible contrast on the workbench code surface in each mode. */
const ansiPalettes = {
  dark: {
    black: '#6e7681',
    red: '#ff7b72',
    green: '#7ee787',
    yellow: '#e3b341',
    blue: '#79c0ff',
    magenta: '#d2a8ff',
    cyan: '#76e3ea',
    white: '#e6edf3',
    brightBlack: '#8b949e',
    brightRed: '#ffa198',
    brightGreen: '#aff5b4',
    brightYellow: '#f8e3a1',
    brightBlue: '#a5d6ff',
    brightMagenta: '#e2c5ff',
    brightCyan: '#b3f0ff',
    brightWhite: '#ffffff',
  },
  light: {
    black: '#1f2328',
    red: '#a40e26',
    green: '#116329',
    yellow: '#805400',
    blue: '#0550ae',
    magenta: '#6639ba',
    cyan: '#096b72',
    white: '#545d68',
    brightBlack: '#59636e',
    brightRed: '#cf222e',
    brightGreen: '#1a7f37',
    brightYellow: '#8a6100',
    brightBlue: '#0969da',
    brightMagenta: '#8250df',
    brightCyan: '#087887',
    brightWhite: '#424a53',
  },
} satisfies Record<ThemeMode, ITheme>;

/** Projects the resolved workbench colors to xterm, whose renderer needs actual color values. */
export function terminalTheme(mode: ThemeMode, style: CSSStyleDeclaration): ITheme {
  const foreground = style.getPropertyValue('--sf-text').trim() || ansiPalettes[mode].black;
  const background = style.getPropertyValue('--sf-code-bg').trim() || undefined;
  return {
    ...ansiPalettes[mode],
    foreground,
    background,
    cursor: foreground,
    cursorAccent: background,
    selectionBackground: mode === 'dark' ? '#58a6ff55' : '#0969da40',
  };
}
