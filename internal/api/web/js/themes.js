// The terminal themes atrium ships, ported from the operator's Windows Terminal schemes with the same names and
// colours. In the picker's order: by `themeFamily`, then darkest background first.
const TERM_THEMES = {
  // The board's own palette, for a terminal that should not look pasted in.
  "atrium": {
    background: "#040B14", foreground: "#D7DBE3", cursor: "#00E3B0",
    selectionBackground: "#173A57"
  },
  // Neutral: grey and near-black backgrounds.
  "pitch": {background: "#000000", foreground: "#e8e8e8", cursor: "#00e5ff", selectionBackground: "#2a3a4a", selectionForeground: "#ffffff", black: "#1a1a1a", red: "#ff5c57", green: "#5af78e", yellow: "#f3f99d", blue: "#57c7ff", magenta: "#ff6ac1", cyan: "#9aedfe", white: "#e8e8e8", brightBlack: "#7a7a7a", brightRed: "#ff8d89", brightGreen: "#8cf9b0", brightYellow: "#f7fbba", brightBlue: "#89d8ff", brightMagenta: "#ff97d4", brightCyan: "#b8f2fe", brightWhite: "#f6f6f6"},
  "ink-dark": {background: "#06080f", foreground: "#c8d0f0", cursor: "#6878d0", selectionBackground: "#323a66", selectionForeground: "#dce4ff", black: "#040508", red: "#ff5c70", green: "#74c874", yellow: "#e6ba50", blue: "#6878d0", magenta: "#b876d0", cyan: "#5cc0c0", white: "#c8d0f0", brightBlack: "#73788d", brightRed: "#ff8090", brightGreen: "#92d892", brightYellow: "#f0ca68", brightBlue: "#8898e0", brightMagenta: "#d898e0", brightCyan: "#80d4d8", brightWhite: null},
  "worktrees": {background: "#141414", foreground: "#e8e8e8", cursor: "#d0d0d0", selectionBackground: "#404060", selectionForeground: "#f8f8f8", black: "#1a1a1a", red: "#e05050", green: "#80c080", yellow: "#e0b070", blue: "#7090d0", magenta: "#c080c0", cyan: "#60c0c0", white: "#c8c8c8", brightBlack: "#505050", brightRed: "#ff7080", brightGreen: "#a0e0a0", brightYellow: "#f0c890", brightBlue: "#90b0f0", brightMagenta: "#e0a0e0", brightCyan: "#90e0e0", brightWhite: "#f8f8f8"},
  "rose-pine": {background: "#191724", foreground: "#e0def4", cursor: "#ebbcba", selectionBackground: "#403d52", selectionForeground: "#e0def4", black: "#26233a", red: "#eb6f92", green: "#3e8fb0", yellow: "#f6c177", blue: "#9ccfd8", magenta: "#c4a7e7", cyan: "#ebbcba", white: "#e0def4", brightBlack: "#858299", brightRed: "#f19ab3", brightGreen: "#78b1c8", brightYellow: "#f9d4a0", brightBlue: "#badde4", brightMagenta: "#d6c1ee", brightCyan: "#f1d0cf", brightWhite: "#f3f2fb"},
  "tokyo-night": {background: "#1a1b26", foreground: "#c0caf5", cursor: "#c0caf5", selectionBackground: "#283457", selectionForeground: "#c0caf5", black: "#15161e", red: "#f7768e", green: "#9ece6a", yellow: "#e0af68", blue: "#7aa2f7", magenta: "#bb9af7", cyan: "#7dcfff", white: "#a9b1d6", brightBlack: "#7f85a5", brightRed: "#f99fb0", brightGreen: "#bbdd97", brightYellow: "#e9c795", brightBlue: "#a2bef9", brightMagenta: "#cfb8f9", brightCyan: "#a4ddff", brightWhite: "#c0caf5"},
  "catppuccin-mocha": {background: "#1e1e2e", foreground: "#cdd6f4", cursor: "#f5e0dc", selectionBackground: "#45475a", selectionForeground: "#cdd6f4", black: "#45475a", red: "#f38ba8", green: "#a6e3a1", yellow: "#f9e2af", blue: "#89b4fa", magenta: "#f5c2e7", cyan: "#94e2d5", white: "#bac2de", brightBlack: "#848799", brightRed: "#f7aec2", brightGreen: "#c1ebbd", brightYellow: "#fbebc7", brightBlue: "#accbfc", brightMagenta: "#f8d4ee", brightCyan: "#b4ebe2", brightWhite: "#a6adc8"},
  "monokai": {background: "#272822", foreground: "#f8f8f2", cursor: "#f92672", selectionBackground: "#49483e", selectionForeground: "#f8f8f2", black: "#272822", red: "#fa518e", green: "#a6e22e", yellow: "#f4bf75", blue: "#66d9ef", magenta: "#ae81ff", cyan: "#a1efe4", white: "#f8f8f2", brightBlack: "#8f908a", brightRed: "#fc85b0", brightGreen: "#c1eb6d", brightYellow: "#f7d29e", brightBlue: "#94e4f4", brightMagenta: "#c6a7ff", brightCyan: "#bdf4ec", brightWhite: null},
  "gruvbox-dark": {background: "#282828", foreground: "#ebdbb2", cursor: "#fe8019", selectionBackground: "#504945", selectionForeground: "#ebdbb2", black: "#1d2021", red: "#e36c61", green: "#98971a", yellow: "#d79921", blue: "#63999b", magenta: "#bf7e9c", cyan: "#689d6a", white: "#a89984", brightBlack: "#979182", brightRed: "#fb5844", brightGreen: "#b8bb26", brightYellow: "#fabd2f", brightBlue: "#83a598", brightMagenta: "#d3869b", brightCyan: "#8ec07c", brightWhite: null},
  "dracula": {background: "#282a36", foreground: "#f8f8f2", cursor: "#f8f8f2", selectionBackground: "#44475a", selectionForeground: "#f8f8f2", black: "#21222c", red: "#ff5555", green: "#50fa7b", yellow: "#f1fa8c", blue: "#bd93f9", magenta: "#ff79c6", cyan: "#8be9fd", white: "#f8f8f2", brightBlack: "#909194", brightRed: "#ff6e6e", brightGreen: "#69ff94", brightYellow: "#ffffa5", brightBlue: "#d6acff", brightMagenta: "#ff92df", brightCyan: "#a4ffff", brightWhite: null},
  "one-dark": {background: "#282c34", foreground: "#b2b8c4", cursor: "#528bff", selectionBackground: "#3e4451", selectionForeground: "#d7dae0", black: "#21252b", red: "#e2757d", green: "#98c379", yellow: "#e5c07b", blue: "#61afef", magenta: "#c678dd", cyan: "#56b6c2", white: "#b2b8c4", brightBlack: "#90959e", brightRed: "#e9989e", brightGreen: "#b7d5a1", brightYellow: "#edd3a3", brightBlue: "#90c7f4", brightMagenta: "#d7a1e7", brightCyan: "#89ccd4", brightWhite: "#ffffff"},
  "ad-hoc": {background: "#2e3440", foreground: "#d8dee9", cursor: "#88c0d0", selectionBackground: "#495e6b", selectionForeground: "#eceff4", black: "#3b4252", red: "#bf616a", green: "#a3be8c", yellow: "#ebcb8b", blue: "#81a1c1", magenta: "#b48ead", cyan: "#88c0d0", white: "#e5e9f0", brightBlack: "#979da9", brightRed: "#bf616a", brightGreen: "#a3be8c", brightYellow: "#ebcb8b", brightBlue: "#81a1c1", brightMagenta: "#b48ead", brightCyan: "#8fbcbb", brightWhite: null},
  "nord": {background: "#2e3440", foreground: "#d8dee9", cursor: "#88c0d0", selectionBackground: "#495e6b", selectionForeground: "#eceff4", black: "#3b4252", red: "#d18d94", green: "#a3be8c", yellow: "#ebcb8b", blue: "#81a1c1", magenta: "#b793b0", cyan: "#88c0d0", white: "#e5e9f0", brightBlack: "#979da9", brightRed: "#dfafb4", brightGreen: "#bfd2af", brightYellow: "#f1dbae", brightBlue: "#a7bdd4", brightMagenta: "#cbb0c6", brightCyan: "#8fbcbb", brightWhite: null},
  "slate": {background: "#3e4c5e", foreground: "#eef2f7", cursor: "#a8c8f0", selectionBackground: "#2c3848", selectionForeground: "#eef2f7", black: "#08040e", red: "#ffa7b3", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#c2becb", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "fog": {background: "#dde2e8", foreground: "#1d2530", cursor: "#2f6fde", selectionBackground: "#b4c0d0", selectionForeground: "#10161e", black: "#1d2530", red: "#b0252f", green: "#1f6e2e", yellow: "#7a5600", blue: "#1f4fb0", magenta: "#8a2c96", cyan: "#0b6670", white: "#434b55", brightBlack: "#5f6368", brightRed: "#9b2129", brightGreen: "#1b6128", brightYellow: "#6b4c00", brightBlue: "#1b469b", brightMagenta: "#792784", brightCyan: "#0a5a63", brightWhite: "#11161d"},
  "newsprint": {background: "#e8e6e1", foreground: "#1f1f1f", cursor: "#444444", selectionBackground: "#c4c0b6", selectionForeground: "#111111", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#227430", brightYellow: "#7c5e00", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  "catppuccin-latte": {background: "#eff1f5", foreground: "#4c4f69", cursor: "#bd7767", selectionBackground: "#ccd0da", selectionForeground: "#4c4f69", black: "#5c5f77", red: "#d20f39", green: "#317a21", yellow: "#935e13", blue: "#1d62eb", magenta: "#9f508a", cyan: "#13787d", white: "#686b80", brightBlack: "#686a77", brightRed: "#b90d32", brightGreen: "#2c6e1e", brightYellow: "#855512", brightBlue: "#1958d4", brightMagenta: "#90497d", brightCyan: "#116c71", brightWhite: "#4c4f69"},
  "porcelain": {background: "#fbfaf7", foreground: "#24292f", cursor: "#0b7285", selectionBackground: "#d9e4f0", selectionForeground: "#10161e", black: "#24292f", red: "#c92a2a", green: "#28823a", yellow: "#8a6100", blue: "#1c5fd0", magenta: "#9c36b5", cyan: "#0c7480", white: "#4f5357", brightBlack: "#6f7071", brightRed: "#b12525", brightGreen: "#247435", brightYellow: "#795500", brightBlue: "#1954b7", brightMagenta: "#89309f", brightCyan: "#0b6671", brightWhite: "#16191c"},
  // Red.
  "blood-moon": {background: "#1c0606", foreground: "#f8d8d0", cursor: "#ff5060", selectionBackground: "#712228", selectionForeground: "#ffe8e0", black: "#110303", red: "#ff4444", green: "#7abf72", yellow: "#e8b860", blue: "#7098d0", magenta: "#c878c0", cyan: "#72c0b8", white: "#f8d8d0", brightBlack: "#937773", brightRed: "#ff7070", brightGreen: "#94d48c", brightYellow: "#f0cc80", brightBlue: "#8ab0e0", brightMagenta: "#da98d8", brightCyan: "#90d4cc", brightWhite: null},
  "ruby-night": {background: "#1e0505", foreground: "#ff6b6b", cursor: "#ff9a9a", selectionBackground: "#5a1414", selectionForeground: "#ff6b6b", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "coral-ink": {background: "#141012", foreground: "#ff9a80", cursor: "#ffc0a8", selectionBackground: "#4a2a28", selectionForeground: "#ff9a80", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "crimson-cave": {background: "#260a0a", foreground: "#f5d5d0", cursor: "#e85050", selectionBackground: "#742626", selectionForeground: "#ffe4dc", black: "#180606", red: "#e84040", green: "#78bc70", yellow: "#e8b460", blue: "#6890c8", magenta: "#c070b8", cyan: "#70bbb0", white: "#f5d5d0", brightBlack: "#967875", brightRed: "#f07070", brightGreen: "#92d088", brightYellow: "#f0c878", brightBlue: "#88acd8", brightMagenta: "#d890d0", brightCyan: "#8ed0c8", brightWhite: null},
  "rosewood": {background: "#2c1216", foreground: "#f0d8d8", cursor: "#ff8d8d", selectionBackground: "#6b373a", selectionForeground: "#ffe6e6", black: "#1a0a0c", red: "#ff5a6e", green: "#a8c285", yellow: "#e8b66e", blue: "#7fa3c2", magenta: "#c790c8", cyan: "#7dbfb5", white: "#f0d8d8", brightBlack: "#967d7f", brightRed: "#ff7a8d", brightGreen: "#bbd09a", brightYellow: "#f0c987", brightBlue: "#9cb9d2", brightMagenta: "#d8a9d8", brightCyan: "#9ed3c9", brightWhite: null},
  "discourse": {background: "#3b1e15", foreground: "#f0d8c4", cursor: "#e07845", selectionBackground: "#794027", selectionForeground: "#ffe8d4", black: "#28140d", red: "#e8516a", green: "#b9c270", yellow: "#e07845", blue: "#8fa9bd", magenta: "#cf8fc4", cyan: "#7ec4b3", white: "#f0d8c4", brightBlack: "#a48a7b", brightRed: "#ff7589", brightGreen: "#c8cf85", brightYellow: "#f08e62", brightBlue: "#a8c0d2", brightMagenta: "#dca6cf", brightCyan: "#9bd2c0", brightWhite: null},
  "terracotta": {background: "#3b1e15", foreground: "#f0d8c4", cursor: "#e07845", selectionBackground: "#794027", selectionForeground: "#ffe8d4", black: "#28140d", red: "#e8516a", green: "#b9c270", yellow: "#e07845", blue: "#8fa9bd", magenta: "#cf8fc4", cyan: "#7ec4b3", white: "#f0d8c4", brightBlack: "#a48a7b", brightRed: "#ff7589", brightGreen: "#c8cf85", brightYellow: "#f08e62", brightBlue: "#a8c0d2", brightMagenta: "#dca6cf", brightCyan: "#9bd2c0", brightWhite: null},
  "tangent": {background: "#5a0f1a", foreground: "#f8e0e0", cursor: "#ff90a0", selectionBackground: "#8a2a38", selectionForeground: "#f8e8e8", black: "#300810", red: "#ff7888", green: "#a8c878", yellow: "#e8b858", blue: "#80a0e8", magenta: "#e090c0", cyan: "#60c8c0", white: "#e8c8c8", brightBlack: "#bb8b92", brightRed: "#ff98a8", brightGreen: "#c0e080", brightYellow: "#f8d080", brightBlue: "#a0b8ff", brightMagenta: "#f0a0d0", brightCyan: "#80e0e0", brightWhite: "#f8e8e8"},
  "orange-coral": {background: "#6b2a1b", foreground: "#f0d8c4", cursor: "#e07845", selectionBackground: "#b5502f", selectionForeground: "#fff4e8", black: "#28140d", red: "#f090a0", green: "#b9c270", yellow: "#e79872", blue: "#96aec1", magenta: "#d398c9", cyan: "#7ec4b3", white: "#f0d8c4", brightBlack: "#c8a491", brightRed: "#ff8697", brightGreen: "#c8cf85", brightYellow: "#f19368", brightBlue: "#a8c0d2", brightMagenta: "#dca6cf", brightCyan: "#9bd2c0", brightWhite: null},
  "brick": {background: "#8a2a22", foreground: "#fff0ea", cursor: "#ffb0a0", selectionBackground: "#b04a40", selectionForeground: "#fff0ea", black: "#08040e", red: "#ffa7b3", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#c2becb", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "ruby-day": {background: "#fbd6d2", foreground: "#6e0a0a", cursor: "#a01818", selectionBackground: "#f0a8a0", selectionForeground: "#6e0a0a", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#765900", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0d6770", brightWhite: "#111111"},
  // Orange and brown.
  "wrought-iron": {background: "#1a0e08", foreground: "#f0d5b8", cursor: "#c06040", selectionBackground: "#653321", selectionForeground: "#ffe8d0", black: "#100804", red: "#e84838", green: "#7cc070", yellow: "#e8a830", blue: "#6490c8", magenta: "#ba76ba", cyan: "#6ebcac", white: "#f0d5b8", brightBlack: "#8e7967", brightRed: "#f07060", brightGreen: "#94d088", brightYellow: "#f0c050", brightBlue: "#84ace0", brightMagenta: "#d092d2", brightCyan: "#8cccc0", brightWhite: null},
  "molten": {background: "#1e1005", foreground: "#f8e0c0", cursor: "#ff8040", selectionBackground: "#673418", selectionForeground: "#fff0d8", black: "#130a02", red: "#ff5040", green: "#82c870", yellow: "#f0b030", blue: "#6898d0", magenta: "#c07abe", cyan: "#72c0b0", white: "#f8e0c0", brightBlack: "#8f7c66", brightRed: "#ff8060", brightGreen: "#9cd888", brightYellow: "#f8cc58", brightBlue: "#88b4e0", brightMagenta: "#d898d4", brightCyan: "#90d4c4", brightWhite: null},
  "amber-dusk": {background: "#201505", foreground: "#f5ddb8", cursor: "#e07030", selectionBackground: "#683715", selectionForeground: "#ffedd0", black: "#140e02", red: "#f05038", green: "#80c470", yellow: "#eaac30", blue: "#6690c8", magenta: "#bc78bc", cyan: "#70beb0", white: "#f5ddb8", brightBlack: "#8f7d62", brightRed: "#f07858", brightGreen: "#98d488", brightYellow: "#f0c850", brightBlue: "#86b0e0", brightMagenta: "#d494d4", brightCyan: "#8ed0c4", brightWhite: null},
  "admin-danger": {background: "#3a1b08", foreground: "#ffe8c4", cursor: "#ff9933", selectionBackground: "#6b3514", selectionForeground: "#fff4d6", black: "#2a1206", red: "#ff5c3c", green: "#d4c46a", yellow: "#ffaa33", blue: "#88b6c2", magenta: "#d18df0", cyan: "#7bd6c4", white: "#ffe8c4", brightBlack: "#a08770", brightRed: "#ff8866", brightGreen: "#e6dd80", brightYellow: "#ffcc55", brightBlue: "#a5d0dd", brightMagenta: "#e5b0ff", brightCyan: "#a8f0e0", brightWhite: null},
  "cocoa": {background: "#2b1e16", foreground: "#e8d8c4", cursor: "#d8a373", selectionBackground: "#5f4632", selectionForeground: "#f5e9d6", black: "#1f150f", red: "#d56973", green: "#9bbf63", yellow: "#d8a373", blue: "#6c92ab", magenta: "#b986b5", cyan: "#76b8a8", white: "#e8d8c4", brightBlack: "#958677", brightRed: "#e87580", brightGreen: "#b2d480", brightYellow: "#e6b88a", brightBlue: "#8baac0", brightMagenta: "#d09acb", brightCyan: "#92cdbd", brightWhite: null},
  "pumpkin": {background: "#4a1f08", foreground: "#ffe2b8", cursor: "#ff8c1a", selectionBackground: "#7a3812", selectionForeground: "#fff1d6", black: "#321204", red: "#ff5a3a", green: "#c8c768", yellow: "#ff9933", blue: "#7fb2c4", magenta: "#d68fe8", cyan: "#7ad1bb", white: "#ffe2b8", brightBlack: "#ad8f75", brightRed: "#ff8866", brightGreen: "#dde088", brightYellow: "#ffb15a", brightBlue: "#a3cedc", brightMagenta: "#e6b3ee", brightCyan: "#a6e8d6", brightWhite: null},
  "orange-tangerine": {background: "#74310e", foreground: "#ffe2b8", cursor: "#ff8c1a", selectionBackground: "#ac5513", selectionForeground: "#fff1d6", black: "#321204", red: "#ff9985", green: "#c8c768", yellow: "#ff9d3b", blue: "#8ebbcb", magenta: "#dc9feb", cyan: "#7ad1bb", white: "#ffe2b8", brightBlack: "#d5ad85", brightRed: "#ff997b", brightGreen: "#dde088", brightYellow: "#ffb15a", brightBlue: "#a3cedc", brightMagenta: "#e6b3ee", brightCyan: "#a6e8d6", brightWhite: null},
  "orange-marigold": {background: "#c47a14", foreground: "#150d00", cursor: "#150d00", selectionBackground: "#ffcf7a", selectionForeground: "#150d00", black: "#200e02", red: "#4f0000", green: "#09290d", yellow: "#2b2100", blue: "#062249", magenta: "#380d49", cyan: "#00272c", white: "#281505", brightBlack: "#241400", brightRed: "#4e0000", brightGreen: "#09290d", brightYellow: "#2b2000", brightBlue: "#062247", brightMagenta: "#380d48", brightCyan: "#00262b", brightWhite: null},
  "sorbet": {background: "#f4b8a4", foreground: "#3c1408", cursor: "#a8320c", selectionBackground: "#e08e74", selectionForeground: "#2a0c04", black: "#3c1408", red: "#8c1414", green: "#14561e", yellow: "#5c4200", blue: "#143c8c", magenta: "#6e1c74", cyan: "#06525a", white: "#5f3426", brightBlack: "#6a493e", brightRed: "#7b1212", brightGreen: "#124c1a", brightYellow: "#513a00", brightBlue: "#12357b", brightMagenta: "#611966", brightCyan: "#05484f", brightWhite: "#240c05"},
  "peach": {background: "#fbd9c4", foreground: "#4a1e08", cursor: "#9a3c0c", selectionBackground: "#f0ac84", selectionForeground: "#4a1e08", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#765900", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  // Gold and yellow.
  "amber-crt": {background: "#0c0800", foreground: "#ffb000", cursor: "#ffcc40", selectionBackground: "#4a3300", selectionForeground: "#fff0c8", black: "#1a1200", red: "#ff6a3a", green: "#a8d060", yellow: "#ffd040", blue: "#78b0f0", magenta: "#e08ad0", cyan: "#6ad8c8", white: "#ffd890", brightBlack: "#a07830", brightRed: "#ff8a60", brightGreen: "#c0e080", brightYellow: "#ffe070", brightBlue: "#98c4ff", brightMagenta: "#f0a8e0", brightCyan: "#90e8da", brightWhite: "#fff0c8"},
  "gold-night": {background: "#1a1400", foreground: "#f5c542", cursor: "#ffe08a", selectionBackground: "#4e3e08", selectionForeground: "#f5c542", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "old-gold": {background: "#1a1600", foreground: "#f5f0b8", cursor: "#d4aa20", selectionBackground: "#52420a", selectionForeground: "#fffff0", black: "#100e00", red: "#e85848", green: "#82c470", yellow: "#d4aa20", blue: "#6698d0", magenta: "#c080c8", cyan: "#70bfb8", white: "#f5f0b8", brightBlack: "#88835c", brightRed: "#f08070", brightGreen: "#9cd48a", brightYellow: "#e8cc50", brightBlue: "#86b2e0", brightMagenta: "#d4a0d8", brightCyan: "#8ed4cc", brightWhite: null},
  "tarnished": {background: "#1c1808", foreground: "#f0eab8", cursor: "#c8a030", selectionBackground: "#544415", selectionForeground: "#fffce0", black: "#100e04", red: "#e45848", green: "#80c070", yellow: "#c8a030", blue: "#6494cc", magenta: "#bc7cc4", cyan: "#6ebcb4", white: "#f0eab8", brightBlack: "#8a8564", brightRed: "#f07868", brightGreen: "#98d08a", brightYellow: "#e0c050", brightBlue: "#84b0e0", brightMagenta: "#d09cd8", brightCyan: "#8cd0c8", brightWhite: null},
  "admin-caution": {background: "#3d2e0f", foreground: "#fff4d0", cursor: "#ffcc00", selectionBackground: "#705618", selectionForeground: "#fffae0", black: "#2a1f08", red: "#ff6b6b", green: "#cad669", yellow: "#ffaa00", blue: "#7fa9c8", magenta: "#d29be8", cyan: "#7ed4c2", white: "#fff4d0", brightBlack: "#a59a7e", brightRed: "#ff8a8a", brightGreen: "#dde888", brightYellow: "#ffcc44", brightBlue: "#9cc5dc", brightMagenta: "#e0b5f0", brightCyan: "#a3f0e0", brightWhite: null},
  "dune": {background: "#dcc8a0", foreground: "#33240a", cursor: "#8a4a10", selectionBackground: "#c0a674", selectionForeground: "#201604", black: "#33240a", red: "#8e1a14", green: "#1c5a1c", yellow: "#5e4400", blue: "#183e8c", magenta: "#701e70", cyan: "#08545a", white: "#504126", brightBlack: "#5c513c", brightRed: "#7d1712", brightGreen: "#194f19", brightYellow: "#533c00", brightBlue: "#15377b", brightMagenta: "#631a63", brightCyan: "#074a4f", brightWhite: "#1f1606"},
  "gold-day": {background: "#f8e7a8", foreground: "#5a4200", cursor: "#7a5a00", selectionBackground: "#e8cc68", selectionForeground: "#5a4200", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#7c5e00", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  "butter": {background: "#f4e8b0", foreground: "#3a2e00", cursor: "#8a5a00", selectionBackground: "#e0cc70", selectionForeground: "#241c00", black: "#3a2e00", red: "#a02020", green: "#1e6a20", yellow: "#6e4c00", blue: "#1e48a0", magenta: "#862a80", cyan: "#0c646a", white: "#4a3e10", brightBlack: "#6a5c28", brightRed: "#b0281e", brightGreen: "#1a6620", brightYellow: "#7e5800", brightBlue: "#2654b6", brightMagenta: "#982e90", brightCyan: "#0e7078", brightWhite: "#241c00"},
  "gruvbox-light": {background: "#fbf1c7", foreground: "#3c3836", cursor: "#d65d0e", selectionBackground: "#d5c4a1", selectionForeground: "#3c3836", black: "#3c3836", red: "#cc241d", green: "#707013", yellow: "#8e6516", blue: "#3d7578", magenta: "#9c5676", cyan: "#4d744e", white: "#75685e", brightBlack: "#75695d", brightRed: "#9d0006", brightGreen: "#68640c", brightYellow: "#86570f", brightBlue: "#076678", brightMagenta: "#8f3f71", brightCyan: "#396a4c", brightWhite: "#282828"},
  "solarized-light": {background: "#fdf6e3", foreground: "#546a70", cursor: "#586e75", selectionBackground: "#eee8d5", selectionForeground: "#073642", black: "#073642", red: "#d3302d", green: "#687700", yellow: "#8a6800", blue: "#1f72ac", magenta: "#c6337a", cyan: "#207a74", white: "#586e75", brightBlack: "#647072", brightRed: "#af4113", brightGreen: "#596c00", brightYellow: "#7f6000", brightBlue: "#1868a5", brightMagenta: "#595da1", brightCyan: "#1b6e67", brightWhite: "#002b36"},
  // Olive and lime.
  "absinthe": {background: "#0e1403", foreground: "#dff0a8", cursor: "#c6f032", selectionBackground: "#3a4a10", selectionForeground: "#f4ffd0", black: "#080c02", red: "#ff7a5c", green: "#a4e04a", yellow: "#e8d44a", blue: "#6fb0e8", magenta: "#d08ae0", cyan: "#5cd8b0", white: "#dff0a8", brightBlack: "#7b855f", brightRed: "#ffa28d", brightGreen: "#bfe980", brightYellow: "#efe180", brightBlue: "#9ac8ef", brightMagenta: "#deade9", brightCyan: "#8de4c8", brightWhite: "#f2f9dc"},
  "khaki-night": {background: "#181a04", foreground: "#eaecb0", cursor: "#a0a840", selectionBackground: "#444818", selectionForeground: "#f8fadc", black: "#0e1002", red: "#e05848", green: "#7ec870", yellow: "#c0a830", blue: "#6092cc", magenta: "#b878c4", cyan: "#6cbab2", white: "#eaecb0", brightBlack: "#85875d", brightRed: "#ee7868", brightGreen: "#98d88a", brightYellow: "#dac450", brightBlue: "#80aee0", brightMagenta: "#d098d8", brightCyan: "#8cccc4", brightWhite: null},
  "olive": {background: "#4a5218", foreground: "#f4f6dc", cursor: "#d8e870", selectionBackground: "#363c10", selectionForeground: "#f4f6dc", black: "#08040e", red: "#ffadb8", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#c7c3cf", brightRed: "#ffacbc", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "lime": {background: "#e2f2b8", foreground: "#2a3a00", cursor: "#4a6a00", selectionBackground: "#c0e070", selectionForeground: "#2a3a00", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#7c5e00", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  // Green.
  "matrix": {background: "#020a02", foreground: "#a4ffa4", cursor: "#00ff66", selectionBackground: "#02471b", selectionForeground: "#e8ffe8", black: "#031003", red: "#ff5c5c", green: "#00cc44", yellow: "#cccc44", blue: "#5dbbd6", magenta: "#a05fb0", cyan: "#3fbfaa", white: "#a4ffa4", brightBlack: "#538553", brightRed: "#ff8080", brightGreen: "#33ff66", brightYellow: "#e8e858", brightBlue: "#88d4e6", brightMagenta: "#c089d2", brightCyan: "#65d8c3", brightWhite: null},
  "obsidian-grove": {background: "#051505", foreground: "#c8e8c0", cursor: "#50d050", selectionBackground: "#1c4d1c", selectionForeground: "#e4fae0", black: "#030e03", red: "#f06060", green: "#50d050", yellow: "#d8b840", blue: "#5898d0", magenta: "#c080c8", cyan: "#5cc0b8", white: "#c8e8c0", brightBlack: "#6a8366", brightRed: "#f08888", brightGreen: "#80e478", brightYellow: "#e8cc60", brightBlue: "#80b4e4", brightMagenta: "#d8a0d8", brightCyan: "#84d4ce", brightWhite: null},
  "jade-shadow": {background: "#081808", foreground: "#cce0cc", cursor: "#5ab860", selectionBackground: "#234c25", selectionForeground: "#e4f4e0", black: "#050f05", red: "#ee6868", green: "#5ab860", yellow: "#d8b440", blue: "#5e96d0", magenta: "#c080c8", cyan: "#60beb8", white: "#cce0cc", brightBlack: "#728472", brightRed: "#f08888", brightGreen: "#82cc80", brightYellow: "#e8c860", brightBlue: "#80b2e4", brightMagenta: "#d4a0d8", brightCyan: "#86ceca", brightWhite: null},
  "emerald-night": {background: "#041a0c", foreground: "#4ade80", cursor: "#86efac", selectionBackground: "#145a2c", selectionForeground: "#4ade80", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "deep-fern": {background: "#0c1e0c", foreground: "#d0e8c8", cursor: "#68c060", selectionBackground: "#284f25", selectionForeground: "#e8f8e4", black: "#081208", red: "#f06868", green: "#68c060", yellow: "#d8b840", blue: "#6098d0", magenta: "#c282c8", cyan: "#62c0b8", white: "#d0e8c8", brightBlack: "#768b72", brightRed: "#f08c8c", brightGreen: "#88d080", brightYellow: "#e8cc68", brightBlue: "#82b4e4", brightMagenta: "#d4a4d8", brightCyan: "#88d0cc", brightWhite: null},
  "forest-night": {background: "#0a1f12", foreground: "#d4e3d4", cursor: "#7fb069", selectionBackground: "#304e2e", selectionForeground: "#e8f0e0", black: "#0a1610", red: "#c46b6b", green: "#7fb069", yellow: "#d4a373", blue: "#6a9ac4", magenta: "#a3779e", cyan: "#76a89c", white: "#c8d4c0", brightBlack: "#77897b", brightRed: "#e08585", brightGreen: "#9bcc83", brightYellow: "#e8c087", brightBlue: "#8ab4d8", brightMagenta: "#bf95b8", brightCyan: "#94c4b8", brightWhite: null},
  "active-work": {background: "#0f3d1a", foreground: "#e0f0e0", cursor: "#80ff90", selectionBackground: "#2a6a38", selectionForeground: "#f0f8e8", black: "#0a2010", red: "#e68383", green: "#78d878", yellow: "#e0c070", blue: "#7ba0e2", magenta: "#d088c8", cyan: "#68d0c0", white: "#d0e0d0", brightBlack: "#88a688", brightRed: "#ff8888", brightGreen: "#a8f0a8", brightYellow: "#f0d890", brightBlue: "#98b8f0", brightMagenta: "#e0a8d8", brightCyan: "#90f0e0", brightWhite: "#f0f8e8"},
  "active-light": {background: "#1c5a2b", foreground: "#edf8ed", cursor: "#9affa6", selectionBackground: "#3f8250", selectionForeground: "#fefffd", black: "#123a1e", red: "#ffaea8", green: "#90ec90", yellow: "#f2d888", blue: "#aec1f5", magenta: "#efaee6", cyan: "#7ce4d2", white: "#e4f2e4", brightBlack: "#b2c8b2", brightRed: "#ffaba2", brightGreen: "#b8f8b8", brightYellow: "#ffe6a0", brightBlue: "#b0ccff", brightMagenta: "#f4bcec", brightCyan: "#a6f8e8", brightWhite: "#f4fbec"},
  "mint": {background: "#9ad4a8", foreground: "#12301e", cursor: "#0d5a2a", selectionBackground: "#5fb277", selectionForeground: "#0a2413", black: "#12301e", red: "#982525", green: "#175d27", yellow: "#694c0c", blue: "#1e4da3", magenta: "#862c7a", cyan: "#0b5a54", white: "#2a4634", brightBlack: "#3f5746", brightRed: "#962929", brightGreen: "#1a5c28", brightYellow: "#6a4c0a", brightBlue: "#1e4d9e", brightMagenta: "#862e7a", brightCyan: "#0b5b54", brightWhite: "#0a2413"},
  "emerald-day": {background: "#cdf0d6", foreground: "#0b4a22", cursor: "#0e6a2e", selectionBackground: "#96d8a8", selectionForeground: "#0b4a22", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#7c5e00", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  // Teal.
  "aurora": {background: "#04181b", foreground: "#d4f3ea", cursor: "#54f0b8", selectionBackground: "#124a4a", selectionForeground: "#eafff8", black: "#020e10", red: "#ff6f91", green: "#54f0b8", yellow: "#f6e27a", blue: "#6fb8ff", magenta: "#c79bff", cyan: "#4fe3e8", white: "#d4f3ea", brightBlack: "#6f8683", brightRed: "#ff9ab2", brightGreen: "#87f5cd", brightYellow: "#f9eba2", brightBlue: "#9acdff", brightMagenta: "#d8b9ff", brightCyan: "#84ebef", brightWhite: "#eefaf7"},
  "verdigris": {background: "#0d2623", foreground: "#f0dcc8", cursor: "#e8935a", selectionBackground: "#2a5650", selectionForeground: "#fff0e0", black: "#081715", red: "#f0766a", green: "#8fd6a0", yellow: "#e8b45a", blue: "#7ab8d8", magenta: "#d898c0", cyan: "#66d4c2", white: "#f0dcc8", brightBlack: "#898e84", brightRed: "#f59f97", brightGreen: "#b1e2bd", brightYellow: "#efcb8c", brightBlue: "#a2cde4", brightMagenta: "#e4b7d3", brightCyan: "#94e1d4", brightWhite: "#f9f1e9"},
  "solarized-dark": {background: "#002b36", foreground: "#93a1a1", cursor: "#93a1a1", selectionBackground: "#33545b", selectionForeground: "#eee8d5", black: "#073642", red: "#e56765", green: "#859900", yellow: "#b58900", blue: "#3c97d7", magenta: "#de66a0", cyan: "#2aa198", white: "#eee8d5", brightBlack: "#819394", brightRed: "#cb4b16", brightGreen: "#586e75", brightYellow: "#657b83", brightBlue: "#839496", brightMagenta: "#6c71c4", brightCyan: "#93a1a1", brightWhite: null},
  "teal-dusk": {background: "#102e35", foreground: "#d9eaea", cursor: "#5fd7b8", selectionBackground: "#265c59", selectionForeground: "#ecf6f6", black: "#0a1f24", red: "#ff6e6e", green: "#5fd7b8", yellow: "#e6c466", blue: "#6fb5d6", magenta: "#c694e8", cyan: "#7fc6c0", white: "#d9eaea", brightBlack: "#81979a", brightRed: "#ff8e8e", brightGreen: "#86e3c8", brightYellow: "#f0d488", brightBlue: "#8fc8e3", brightMagenta: "#d6abef", brightCyan: "#9bd4cf", brightWhite: null},
  "lagoon": {background: "#083f4e", foreground: "#e2f8fa", cursor: "#5ce6e6", selectionBackground: "#1c6a7a", selectionForeground: "#f2ffff", black: "#05262f", red: "#ff9088", green: "#8ae8a0", yellow: "#f6dc7a", blue: "#8cc4ff", magenta: "#e0a8f4", cyan: "#6ae8e0", white: "#e2f8fa", brightBlack: "#8baab1", brightRed: "#ffb1ac", brightGreen: "#adefbd", brightYellow: "#f9e7a2", brightBlue: "#afd6ff", brightMagenta: "#e9c2f7", brightCyan: "#97efe9", brightWhite: "#f3fcfd"},
  "seafoam": {background: "#1f6b68", foreground: "#eafaf6", cursor: "#9cf0e0", selectionBackground: "#145452", selectionForeground: "#eafaf6", black: "#08040e", red: "#ffd6dc", green: "#a8f0a4", yellow: "#ffe090", blue: "#cfe1ff", magenta: "#f7d4ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#e1dee5", brightRed: "#ffd4dc", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#cee0ff", brightMagenta: "#f9d1ff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "aqua": {background: "#c4ece6", foreground: "#0c3a36", cursor: "#0a6a5e", selectionBackground: "#8ed4c8", selectionForeground: "#0c3a36", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#7c5e00", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0e6c76", brightWhite: "#111111"},
  // Blue.
  "ice-crt": {background: "#020b10", foreground: "#6ae8ff", cursor: "#b8f4ff", selectionBackground: "#0e3a4a", selectionForeground: "#6ae8ff", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "midnight-blue": {background: "#050820", foreground: "#c8d5f8", cursor: "#5580f0", selectionBackground: "#273b78", selectionForeground: "#e0eaff", black: "#030510", red: "#ff6070", green: "#78cc78", yellow: "#e8c050", blue: "#5580f0", magenta: "#c07ae0", cyan: "#60c8c8", white: "#c8d5f8", brightBlack: "#727b99", brightRed: "#ff8898", brightGreen: "#96dc96", brightYellow: "#f0d068", brightBlue: "#80a8ff", brightMagenta: "#d89cf0", brightCyan: "#84dce0", brightWhite: null},
  "midnight-gold": {background: "#0c0c1e", foreground: "#d8d8e0", cursor: "#ffcc66", selectionBackground: "#3a3a5a", black: "#1b1b2b", red: "#e05252", green: "#5fbf5f", yellow: "#e0b040", blue: "#5a8fd0", magenta: "#b070d0", cyan: "#50b0b0", white: "#c8c8d0", brightBlack: "#4a4a5a", brightRed: "#ff7070", brightGreen: "#7fe07f", brightYellow: "#ffd060", brightBlue: "#7fb0f0", brightMagenta: "#d090f0", brightCyan: "#70d0d0", brightWhite: "#f0f0f8"},
  "deep-ocean": {background: "#081828", foreground: "#c0d8f5", cursor: "#4898e0", selectionBackground: "#20486d", selectionForeground: "#dceeff", black: "#050f18", red: "#ff6070", green: "#76ca76", yellow: "#e8bc50", blue: "#4898e0", magenta: "#bc78d8", cyan: "#5ec4c4", white: "#c0d8f5", brightBlack: "#6f849b", brightRed: "#ff8898", brightGreen: "#94da94", brightYellow: "#f0cc68", brightBlue: "#78b4ec", brightMagenta: "#d498e8", brightCyan: "#82d8dc", brightWhite: null},
  "gold-navy": {background: "#0a1530", foreground: "#f0c860", cursor: "#ffe090", selectionBackground: "#2a3a68", selectionForeground: "#f0c860", black: "#08040e", red: "#ff8a9a", green: "#a8f0a4", yellow: "#ffe090", blue: "#a8c8ff", magenta: "#f0b0ff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#9a92a8", brightRed: "#ffa8b8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "arctic-blue": {background: "#062838", foreground: "#c0ecf8", cursor: "#40d0f0", selectionBackground: "#16566b", selectionForeground: "#dcf8ff", black: "#041820", red: "#ff5c6e", green: "#58d888", yellow: "#f0d050", blue: "#40d0f0", magenta: "#c070e0", cyan: "#38d4c8", white: "#c0ecf8", brightBlack: "#6a92a0", brightRed: "#ff88a0", brightGreen: "#80ecaa", brightYellow: "#f8e070", brightBlue: "#70e4ff", brightMagenta: "#d898f0", brightCyan: "#60e8e0", brightWhite: null},
  "ocean-deep": {background: "#0d2440", foreground: "#cfe1f5", cursor: "#5cc4ff", selectionBackground: "#235075", selectionForeground: "#eaf3ff", black: "#091a30", red: "#ff6b7a", green: "#8ad48a", yellow: "#ffd166", blue: "#5cc4ff", magenta: "#c890ff", cyan: "#5fd1c1", white: "#cfe1f5", brightBlack: "#7a8ea5", brightRed: "#ff8b95", brightGreen: "#a4dfa4", brightYellow: "#ffe188", brightBlue: "#7fd4ff", brightMagenta: "#dbb0ff", brightCyan: "#82e0d3", brightWhite: null},
  "dusk-blue": {background: "#100870", foreground: "#d0c8ff", cursor: "#8870ff", selectionBackground: "#4334ad", selectionForeground: "#e8e0ff", black: "#0a0648", red: "#ff5078", green: "#5ecc6e", yellow: "#f0c840", blue: "#8870ff", magenta: "#d060e0", cyan: "#50c8d4", white: "#d0c8ff", brightBlack: "#877fc9", brightRed: "#ff80a8", brightGreen: "#86dc8c", brightYellow: "#f8d860", brightBlue: "#a898ff", brightMagenta: "#e080f4", brightCyan: "#78dce4", brightWhite: null},
  "pull-requests": {background: "#0a2a6a", foreground: "#e0e8f8", cursor: "#90b8ff", selectionBackground: "#3a5098", selectionForeground: "#f0f4f8", black: "#081a40", red: "#e07080", green: "#80d088", yellow: "#e0c070", blue: "#80a8ff", magenta: "#c080d0", cyan: "#70c8e0", white: "#c8d0e0", brightBlack: "#8698bc", brightRed: "#ff8898", brightGreen: "#a0e0a8", brightYellow: "#f0d890", brightBlue: "#a0c0ff", brightMagenta: "#e0a0e0", brightCyan: "#90e0f0", brightWhite: "#f0f4f8"},
  "pure-blue": {background: "#080890", foreground: "#c8d4ff", cursor: "#6888ff", selectionBackground: "#3342c2", selectionForeground: "#e0e8ff", black: "#060660", red: "#ff5473", green: "#60cc70", yellow: "#f0c840", blue: "#6b8aff", magenta: "#c56dea", cyan: "#50c8d8", white: "#c8d4ff", brightBlack: "#838bd7", brightRed: "#ff80a0", brightGreen: "#88dc90", brightYellow: "#f8d860", brightBlue: "#90b0ff", brightMagenta: "#d888f4", brightCyan: "#78dce8", brightWhite: null},
  "cornflower": {background: "#b4c8f2", foreground: "#0e1c48", cursor: "#1e3fae", selectionBackground: "#8aa6e4", selectionForeground: "#081030", black: "#0e1c48", red: "#8c1424", green: "#125420", yellow: "#5a4000", blue: "#123a94", magenta: "#6a1c7c", cyan: "#045058", white: "#2f3e6a", brightBlack: "#45516e", brightRed: "#7b1220", brightGreen: "#104a1c", brightYellow: "#4f3800", brightBlue: "#103382", brightMagenta: "#5d196d", brightCyan: "#04464d", brightWhite: "#08112b"},
  "periwinkle": {background: "#d4d8fa", foreground: "#1c1e5a", cursor: "#3a3cb0", selectionBackground: "#a6aef0", selectionForeground: "#1c1e5a", black: "#1f1f1f", red: "#a01e1e", green: "#1e6424", yellow: "#6a5000", blue: "#1e46a0", magenta: "#7e2a86", cyan: "#0c6068", white: "#3a3a3a", brightBlack: "#5c5a56", brightRed: "#b22a2a", brightGreen: "#1a6620", brightYellow: "#765900", brightBlue: "#2a54b4", brightMagenta: "#923098", brightCyan: "#0d6770", brightWhite: "#111111"},
  "sky": {background: "#cde3f7", foreground: "#0f2a48", cursor: "#1c5cb0", selectionBackground: "#94bde6", selectionForeground: "#08182c", black: "#0f2a48", red: "#a01e2c", green: "#1a6428", yellow: "#6e5000", blue: "#1a44a0", magenta: "#7c2884", cyan: "#0a5e66", white: "#263c58", brightBlack: "#4a5e78", brightRed: "#b02838", brightGreen: "#1a6a2a", brightYellow: "#7e5c00", brightBlue: "#2050b4", brightMagenta: "#8c3096", brightCyan: "#0c6a74", brightWhite: "#08182c"},
  // Purple.
  "lilac-ink": {background: "#0e0818", foreground: "#cfa8ff", cursor: "#e8d0ff", selectionBackground: "#3e2766", selectionForeground: "#f4ecff", black: "#08040e", red: "#ff6a9a", green: "#9adf7a", yellow: "#f6c860", blue: "#78a8ff", magenta: "#d89cff", cyan: "#5ad8ea", white: "#e4d4ff", brightBlack: "#8a78a8", brightRed: "#ff8ab0", brightGreen: "#b4ec98", brightYellow: "#ffd884", brightBlue: "#9cc0ff", brightMagenta: "#e6baff", brightCyan: "#84e6f4", brightWhite: "#f4ecff"},
  "shadow-realm": {background: "#0c0520", foreground: "#ddc8f8", cursor: "#9060f0", selectionBackground: "#472e7e", selectionForeground: "#eedfff", black: "#070314", red: "#ff5070", green: "#80cc70", yellow: "#e8c050", blue: "#7080f0", magenta: "#c060e8", cyan: "#60c8d0", white: "#ddc8f8", brightBlack: "#817299", brightRed: "#ff7898", brightGreen: "#9cdc8c", brightYellow: "#f0d068", brightBlue: "#9098ff", brightMagenta: "#d888f4", brightCyan: "#80dce4", brightWhite: null},
  "deep-amethyst": {background: "#100520", foreground: "#e0c8f8", cursor: "#9050d8", selectionBackground: "#502b7c", selectionForeground: "#f0e0ff", black: "#0a0314", red: "#ff5878", green: "#7eca6e", yellow: "#e8bc50", blue: "#6e7eee", magenta: "#be5ee4", cyan: "#5ec4cc", white: "#e0c8f8", brightBlack: "#847299", brightRed: "#ff80a0", brightGreen: "#9adc8a", brightYellow: "#f0cc68", brightBlue: "#8ea0ff", brightMagenta: "#d484f0", brightCyan: "#82d8e0", brightWhite: null},
  "midnight-plum": {background: "#140520", foreground: "#e8c8f0", cursor: "#a060d0", selectionBackground: "#532e6f", selectionForeground: "#f4e0ff", black: "#0e0314", red: "#ff587c", green: "#7ecc70", yellow: "#e8bc50", blue: "#7080ec", magenta: "#c060d8", cyan: "#60c4cc", white: "#e8c8f0", brightBlack: "#8b7294", brightRed: "#ff82a8", brightGreen: "#9cdc8c", brightYellow: "#f0cc68", brightBlue: "#90a0ff", brightMagenta: "#d888ec", brightCyan: "#82d8e0", brightWhite: null},
  "neon-grape": {background: "#1a0d2e", foreground: "#f3e8ff", cursor: "#c084fc", selectionBackground: "#503471", selectionForeground: "#faf5ff", black: "#100620", red: "#ff4d8d", green: "#a3e635", yellow: "#fbbf24", blue: "#60a5fa", magenta: "#c084fc", cyan: "#22d3ee", white: "#f3e8ff", brightBlack: "#877b97", brightRed: "#ff6ba1", brightGreen: "#bef264", brightYellow: "#fcd34d", brightBlue: "#7eb5fc", brightMagenta: "#d4a9ff", brightCyan: "#5ee6f5", brightWhite: null},
  "mauve-purple": {background: "#280038", foreground: "#f0d0f0", cursor: "#d060d0", selectionBackground: "#672471", selectionForeground: "#fce8ff", black: "#1a0026", red: "#ff5070", green: "#70cc70", yellow: "#f0cc50", blue: "#8870f0", magenta: "#d060d0", cyan: "#58ccd8", white: "#f0d0f0", brightBlack: "#98749f", brightRed: "#ff80a0", brightGreen: "#90dc90", brightYellow: "#f8dc68", brightBlue: "#a898ff", brightMagenta: "#e880e8", brightCyan: "#80dce8", brightWhite: null},
  "imperial-purple": {background: "#180050", foreground: "#dcd0ff", cursor: "#9070ff", selectionBackground: "#482d96", selectionForeground: "#ede8ff", black: "#100038", red: "#ff5878", green: "#68cc68", yellow: "#eec850", blue: "#9070ff", magenta: "#c858e0", cyan: "#50ccd8", white: "#dcd0ff", brightBlack: "#8a79b6", brightRed: "#ff80a0", brightGreen: "#88dc88", brightYellow: "#f8d868", brightBlue: "#a8a0ff", brightMagenta: "#e07af0", brightCyan: "#78dce8", brightWhite: null},
  "synthwave": {background: "#241b2f", foreground: "#ffffff", cursor: "#ff7edb", selectionBackground: "#663963", selectionForeground: "#ffffff", black: "#1a1027", red: "#fe4450", green: "#72f1b8", yellow: "#fede5d", blue: "#36f9f6", magenta: "#ff7edb", cyan: "#03edf9", white: "#ffffff", brightBlack: "#89848f", brightRed: "#ff5874", brightGreen: "#94f3c5", brightYellow: "#fff35c", brightBlue: "#52f6f4", brightMagenta: "#ff8eda", brightCyan: "#41e9f5", brightWhite: null},
  "electric-purple": {background: "#1e0060", foreground: "#e8d8ff", cursor: "#b060ff", selectionBackground: "#5c29a4", selectionForeground: "#f4ecff", black: "#140040", red: "#ff5080", green: "#70d070", yellow: "#f0d050", blue: "#7e70ff", magenta: "#e040d0", cyan: "#50d0e0", white: "#e8d8ff", brightBlack: "#8f79b9", brightRed: "#ff80a8", brightGreen: "#90e090", brightYellow: "#f8e068", brightBlue: "#9898ff", brightMagenta: "#f068e8", brightCyan: "#78e8f0", brightWhite: null},
  "violet-storm": {background: "#4a2580", foreground: "#f2eaff", cursor: "#d0a8ff", selectionBackground: "#6e46a8", selectionForeground: "#ffffff", black: "#2a1050", red: "#ffa8c0", green: "#a8f0a4", yellow: "#ffe090", blue: "#b8d0ff", magenta: "#f8b8ff", cyan: "#98f0e8", white: "#ece4fa", brightBlack: "#c4b0e0", brightRed: "#ffc0d0", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#d0e0ff", brightMagenta: "#fcd0ff", brightCyan: "#bcf8f2", brightWhite: "#ffffff"},
  "wisteria": {background: "#cdb8ee", foreground: "#24104a", cursor: "#5a26b0", selectionBackground: "#aa8ee0", selectionForeground: "#160830", black: "#24104a", red: "#8a1430", green: "#145222", yellow: "#5a3e00", blue: "#1a3a98", magenta: "#6c1a86", cyan: "#045058", white: "#46326b", brightBlack: "#55476c", brightRed: "#79122a", brightGreen: "#12481e", brightYellow: "#4f3700", brightBlue: "#173386", brightMagenta: "#5f1776", brightCyan: "#04464d", brightWhite: "#160a2c"},
  "lavender": {background: "#ddd0f5", foreground: "#2a1446", cursor: "#6a2fb8", selectionBackground: "#b9a2e6", selectionForeground: "#1a0a30", black: "#2a1446", red: "#a0203c", green: "#1c642e", yellow: "#725206", blue: "#2446a4", magenta: "#7a2a9a", cyan: "#0c6068", white: "#3a2a56", brightBlack: "#5a4876", brightRed: "#ae2846", brightGreen: "#1a5c2a", brightYellow: "#684a04", brightBlue: "#2a52b8", brightMagenta: "#8a32ac", brightCyan: "#0a5860", brightWhite: "#1a0a30"},
  // Pink and magenta.
  "neon-rose": {background: "#160610", foreground: "#ff9cce", cursor: "#ff4fa3", selectionBackground: "#5a1a3c", selectionForeground: "#ffe6f2", black: "#0c0308", red: "#ff5a6a", green: "#8ee08a", yellow: "#ffd070", blue: "#7ab0ff", magenta: "#ff70c0", cyan: "#6ae0e0", white: "#ffd0e8", brightBlack: "#9a6a82", brightRed: "#ff8090", brightGreen: "#aaeca6", brightYellow: "#ffe098", brightBlue: "#a0c8ff", brightMagenta: "#ff9cd6", brightCyan: "#94ecec", brightWhite: "#ffe6f2"},
  "garnet": {background: "#1e0810", foreground: "#f0d5e0", cursor: "#d06070", selectionBackground: "#6a2d39", selectionForeground: "#ffe4ec", black: "#130408", red: "#e84060", green: "#7abf78", yellow: "#e8b860", blue: "#7098c8", magenta: "#c878c0", cyan: "#72c0b8", white: "#f0d5e0", brightBlack: "#8f7780", brightRed: "#f07085", brightGreen: "#94d48e", brightYellow: "#f0cc80", brightBlue: "#8ab0d8", brightMagenta: "#d898d8", brightCyan: "#90d0c8", brightWhite: null},
  "sunset": {background: "#210a20", foreground: "#ffe0cc", cursor: "#ff8a4c", selectionBackground: "#5a2450", selectionForeground: "#fff0e4", black: "#140613", red: "#ff5f6d", green: "#9bdc7a", yellow: "#ffc371", blue: "#8aa8ff", magenta: "#ff7eb6", cyan: "#6fd8d8", white: "#ffe0cc", brightBlack: "#91797c", brightRed: "#ff8f99", brightGreen: "#b9e7a2", brightYellow: "#ffd59c", brightBlue: "#adc2ff", brightMagenta: "#ffa5cc", brightCyan: "#9ae4e4", brightWhite: "#fff3eb"},
  "mulberry": {background: "#450e33", foreground: "#ffe6f4", cursor: "#ff8fcf", selectionBackground: "#7a2c60", selectionForeground: "#fff2fa", black: "#29081f", red: "#ff8a8a", green: "#a8e890", yellow: "#ffd67a", blue: "#a8b8ff", magenta: "#ff9ae0", cyan: "#86e4e0", white: "#ffe6f4", brightBlack: "#a7839a", brightRed: "#ffadad", brightGreen: "#c2efb1", brightYellow: "#ffe2a2", brightBlue: "#c2cdff", brightMagenta: "#ffb8e9", brightCyan: "#aaece9", brightWhite: "#fff5fb"},
  "fuchsia": {background: "#9c1458", foreground: "#fff0f6", cursor: "#ffb0d8", selectionBackground: "#c43c80", selectionForeground: "#ffffff", black: "#4a0628", red: "#ffc0c8", green: "#c8f6b8", yellow: "#fff0b0", blue: "#d0e0ff", magenta: "#ffd0f0", cyan: "#c0f6f0", white: "#ffe8f2", brightBlack: "#f2b4d3", brightRed: "#ffd4d8", brightGreen: "#dcfacc", brightYellow: "#fff6cc", brightBlue: "#e0eaff", brightMagenta: "#ffe0f6", brightCyan: "#d8faf6", brightWhite: "#ffffff"},
  "dusty-rose": {background: "#8a4a62", foreground: "#fff0f4", cursor: "#ffd4e4", selectionBackground: "#6e3448", selectionForeground: "#fff0f4", black: "#08040e", red: "#ffd0d7", green: "#a8f0a4", yellow: "#ffe090", blue: "#c6dbff", magenta: "#f5ccff", cyan: "#90f0e8", white: "#ece8f0", brightBlack: "#dcd9e1", brightRed: "#ffcfd8", brightGreen: "#c4f8c0", brightYellow: "#ffeab0", brightBlue: "#c8dcff", brightMagenta: "#f8ccff", brightCyan: "#b8f8f2", brightWhite: "#ffffff"},
  "blush": {background: "#f6d0e0", foreground: "#4a0f2c", cursor: "#b0246a", selectionBackground: "#e8a0c0", selectionForeground: "#2e0618", black: "#4a0f2c", red: "#a01c30", green: "#1c6a2c", yellow: "#7a5408", blue: "#1e46a0", magenta: "#8a1c6a", cyan: "#0c6468", white: "#5a2a42", brightBlack: "#6e3a54", brightRed: "#b0283c", brightGreen: "#1a6428", brightYellow: "#6e4a06", brightBlue: "#2652b4", brightMagenta: "#9c2278", brightCyan: "#0a5a5e", brightWhite: "#2e0618"}
};

// Themes somebody brought. They come from the daemon and not `localStorage`, because the name is stored on the card and
// has to mean the same colours in every browser. A brought theme with a shipped theme's name wins, and deleting it puts
// atrium's back.
let BROUGHT_THEMES = Object.create(null);

// The palette's fields, in the daemon's order, so the editor draws its boxes from the thing that validates them.
let THEME_SLOTS = [];

// The two tables merged, built once and thrown away when either changes.
let themeTable = null;

// A null prototype, or a theme named `constructor` finds a function.
function allThemes() {
  if (!themeTable) {
    themeTable = Object.assign(Object.create(null), TERM_THEMES, BROUGHT_THEMES);
  }
  return themeTable;
}

// One theme by name, or null. The only way this page looks a theme up.
function themeNamed(name) {
  const n = String(name || "").trim();
  if (!n) return null;
  const t = allThemes()[n];
  return t && typeof t === "object" ? t : null;
}

// The picker's contents, brought ones first. A name in both lists appears once, under `yours`, because that one is
// used.
function themeOptionsHTML(now) {
  return themeOptionsWith(now, "use the project default");
}

// The same list with the first entry, the one that is no theme at all, named for what it means where it is shown.
function themeOptionsWith(now, none) {
  const opt = n => `<option value="${esc(n)}"${n === now ? " selected" : ""}>${esc(n)}</option>`;
  const brought = Object.keys(BROUGHT_THEMES).sort();
  const light = n => { const c = hexRGB(themeNamed(n).background) || { r: 0, g: 0, b: 0 }; return c.r + c.g + c.b; };
  const shipped = Object.keys(TERM_THEMES).sort().filter(n => brought.indexOf(n) < 0);
  const groups = THEME_FAMILIES.map(f => {
    const of = shipped.filter(n => themeFamily(themeNamed(n)) === f).sort((a, b) => light(a) - light(b));
    return of.length ? `<optgroup label="${f}">${of.map(opt).join("")}</optgroup>` : "";
  });
  return `<option value=""${now ? "" : " selected"}>${esc(none)}</option>` +
    (brought.length ? `<optgroup label="yours">${brought.map(opt).join("")}</optgroup>` : "") + groups.join("");
}

// Which group of the picker a theme sits in: its background's hue, or `neutral` for a grey one. A grey or near-black
// background under strongly coloured text, as `matrix` has, goes by the text.
const THEME_FAMILIES = ["neutral", "red", "orange", "gold", "olive", "green", "teal", "blue", "purple", "pink"];
function themeFamily(th) {
  const tone = v => {
    const c = hexRGB(v) || { r: 0, g: 0, b: 0 };
    const mx = Math.max(c.r, c.g, c.b), d = mx - Math.min(c.r, c.g, c.b), sum = 2 * mx - d;
    const hue = !d ? 0 : (60 * (mx === c.r ? (c.g - c.b) / d : mx === c.g ? (c.b - c.r) / d + 2 : (c.r - c.g) / d + 4) + 360) % 360;
    return { hue, chroma: d, sat: d ? d / (sum > 255 ? 510 - sum : sum) : 0 };
  };
  let c = tone(th.background);
  if (c.chroma < 12 || c.sat < 0.23) {
    c = tone(th.foreground);
    if (c.sat <= 0.5 || c.chroma <= 80) return "neutral";
  }
  const h = c.hue;
  return h < 15 || h >= 345 ? "red" : h < 38 ? "orange" : h < 58 ? "gold" : h < 90 ? "olive" : h < 160 ? "green"
    : h < 195 ? "teal" : h < 250 ? "blue" : h < 290 ? "purple" : "pink";
}

// Asked for at boot and again whenever the daemon says they changed. A failure leaves the shipped table alone.
async function loadThemes() {
  let out;
  try { out = await api("/v1/themes"); } catch (e) { return; }
  const next = Object.create(null);
  for (const t of (out.themes || [])) {
    if (t && t.name && t.palette) next[t.name] = t.palette;
  }
  BROUGHT_THEMES = next;
  THEME_SLOTS = out.slots || [];
  themeTable = null;
  themesReadAt = Date.now();
}
// A theme changes on a save, which reloads them, so a rooms event only reads them again when the last read failed or is old.
const THEMES_FRESH_MS = 600000;
let themesReadAt = 0;
function themesStale() { return Date.now() - themesReadAt > THEMES_FRESH_MS; }

// Which theme a session uses: the card's own, else its repo's, else the default. Never the current grouping, which is
// not a fact about the repo. A name nobody defines falls back, and the card keeps the name. `themePreview` is the theme
// picker's, below.
let themePreview = null;
function themeFor(t) {
  return themeSource(t) || (typeof termInheritedTheme === "function" && t && termInheritedTheme(t)) || plainTheme();
}

// The palette a card nobody coloured gets in its terminal: the atrium table with the skin's own surface, text and accent
// over it, so attaching changes nothing about how the card reads and the pane matches the board it sits in.
let plainCache = null;
function plainTheme() {
  const skin = document.documentElement.getAttribute("data-skin") || "";
  if (plainCache && plainCache.skin === skin) return plainCache.theme;
  const probe = document.createElement("span");
  document.body.appendChild(probe);
  const hex = (v, fb) => {
    probe.style.color = "";
    probe.style.color = v;
    const m = getComputedStyle(probe).color.match(/\d+/g);
    return m && m.length >= 3 ? "#" + m.slice(0, 3).map(n => ("0" + (+n).toString(16)).slice(-2)).join("") : fb;
  };
  const root = getComputedStyle(document.documentElement);
  const get = n => root.getPropertyValue(n).trim();
  const base = TERM_THEMES.atrium;
  const theme = Object.assign({}, base, {
    background: hex(get("--card-1") || "", base.background),
    foreground: hex(get("--head") || "", base.foreground),
    cursor: hex(get("--blue") || "", base.cursor),
    selectionBackground: hex(get("--stroke") || "", base.selectionBackground)
  });
  probe.remove();
  plainCache = { skin, theme };
  return theme;
}

// The theme a card was given, by the card, its repo or the user's default, or null for a card nobody coloured. A card
// with null wears the skin's plain look.
function themeSource(t) {
  if (!t) return null;
  const trying = themePreview && t.id === themePreview.id;
  if (cardThemesPlain && !trying) return null;
  const named = themeNamed(trying ? themePreview.name : t.theme);
  if (named) return named;
  return themeNamed(repoColorName(t));
}

// The name a repo colour resolves to for a card, or "". Order: the user's entry for the card's own `provider/org/repo`,
// then the colour of the card that launched it, then the user's default. A repo with no entry is no colour of its own.
function repoColorName(t) {
  const key = repoKeyOf(t);
  const mine = repoColors.get();
  // A nested child never wears its own repo's colour. The list tints it from its parent.
  if (!t.pinned && nestsUnderLauncher(t) && launcherOf(t, typeof lastTasks !== "undefined" ? lastTasks : [])) return "";
  if (key && mine.repos[key]) return mine.repos[key];
  return launcherColor(t, mine) || mine.default;
}

// The colour the card that launched `t` wears, or "": its own theme, else its repo's entry, else its launcher's, up to
// 5 hops.
function launcherColor(t, mine) {
  const tasks = typeof lastTasks !== "undefined" ? lastTasks : [];
  const worker = isSubagent(t);
  for (let at = t, hops = 0; at && at.launcher_id && hops < 5; hops++) {
    const room = roomOf(at.id);
    const up = tasks.find(x => bareId(x.id) === at.launcher_id && roomOf(x.id) === room);
    if (!up) return "";
    if (!worker && themeNamed(up.theme)) return up.theme;
    const key = repoKeyOf(up);
    if (key && mine.repos[key]) return mine.repos[key];
    at = up;
  }
  return "";
}

// `provider/org/repo`, lowercase, or "" when the card has no repo. From the worktree path, else the card's `host` and
// `org` with its repo's name, else the card's own `repo`. Never the branch, worktree folder or title, and a
// `-worktrees` folder is its repo.
function repoKeyOf(t) {
  if (!t) return "";
  const clean = (host, org, repo) => [host.replace(/\.(com|org)$/i, ""), org, repo.replace(/-worktrees$/i, "").replace(/\.git$/i, "")]
    .join("/").toLowerCase();
  const path = String(t.worktree || "").replace(/\\/g, "/");
  const m = path.match(/\/((?:github|gitlab|bitbucket)[^/]*)\/([^/]+)\/([^/]+)/i);
  if (m) return clean(m[1], m[2], m[3]);
  const name = String(t.repo || "").trim().replace(/\\/g, "/").split("/").filter(Boolean).pop() || "";
  if (t.host && t.org && name) return clean(String(t.host), String(t.org), name);
  const parts = String(t.repo || "").trim().replace(/^[a-z+]+:\/\//i, "").split("/").filter(Boolean);
  if (parts.length >= 3) return clean(parts[0], parts[1], parts[2]);
  if (parts.length === 2) return clean("github", parts[0], parts[1]);
  return "";
}

// The card colours, kept on the daemon like the skin: `default` is a theme name or "" for the plain card, and `repos`
// maps `provider/org/repo` to a theme name.
const REPO_COLORS_KEY = "atrium.repoColors";
let repoColorsNow = { default: "", repos: Object.create(null) };
const repoColors = {
  get() {
    return { default: repoColorsNow.default, repos: Object.assign(Object.create(null), repoColorsNow.repos) };
  },
  async set(v) {
    const body = { default: v.default || "", repos: Object.assign({}, v.repos) };
    const s = await api("/v1/settings", { method: "POST", body: JSON.stringify({ card_colors: body }) });
    repoColorsHave(s);
  }
};

function repoColorsHave(s) {
  const c = s && s.card_colors;
  if (!c || typeof c !== "object") return;
  const repos = Object.create(null);
  if (c.repos && typeof c.repos === "object") {
    for (const k of Object.keys(c.repos)) if (typeof c.repos[k] === "string" && c.repos[k]) repos[k] = c.repos[k];
  }
  repoColorsNow = { default: typeof c.default === "string" ? c.default : "", repos };
  cardWearCache = new WeakMap();
  if (typeof lookPaint === "function") lookPaint();
  if (typeof runRefresh === "function") runRefresh();
  repoColorsMoveBrowser();
}

// Entries this browser kept before the daemon did: merged into the daemon's, this browser's winning for the same key,
// saved, and then the browser's copy is removed. Left in place when the save fails, so the next load tries again.
let rcMoving = false;
async function repoColorsMoveBrowser() {
  if (rcMoving) return;
  let old = null;
  try { old = JSON.parse(localStorage.getItem(REPO_COLORS_KEY) || "null"); } catch (e) {}
  const mine = old && old.repos && typeof old.repos === "object" ? old.repos : {};
  const keys = Object.keys(mine).filter(k => typeof mine[k] === "string" && mine[k]);
  if (!keys.length && !(old && old.default)) {
    try { localStorage.removeItem(REPO_COLORS_KEY); } catch (e) {}
    return;
  }
  rcMoving = true;
  try {
    const merged = repoColors.get();
    for (const k of keys) merged.repos[k.toLowerCase()] = mine[k];
    if (!merged.default && typeof old.default === "string") merged.default = old.default;
    await repoColors.set(merged);
    try { localStorage.removeItem(REPO_COLORS_KEY); } catch (e) {}
  } catch (e) {
    console.error("[atrium] card colours did not move to the daemon: " + e);
  } finally { rcMoving = false; }
}

// The last path segment of a project name. `dovholuknf/dotfiles` is `dotfiles`. A label, not a colour rule.
function repoLeaf(name) {
  const parts = String(name || "").split("/").filter(Boolean);
  return parts.length ? parts[parts.length - 1] : "";
}

// Cards drawn in their own terminal's theme, on the stack and the board. Per browser, because it is how one screen
// reads the cards. The terminals list has three settings of its own, below.
let cardColors = localStorage.getItem("atrium.cardColors") === "1";

function toggleCardColors(on) {
  cardColors = !!on;
  try { localStorage.setItem("atrium.cardColors", cardColors ? "1" : "0"); } catch (e) {}
  runRefresh();
}
prefLive("atrium.cardColors", () => {
  toggleCardColors(localStorage.getItem("atrium.cardColors") === "1");
  const box = document.getElementById("s-cardcolors");
  if (box) box.checked = cardColors;
});

// Card colours: customized, or standard, which draws everything in the skin's own colours. The cards' themes stay
// stored. Per browser, and the phone page reads the same key. "plain" and "own" are older stored values and still read
// the same.
const CARD_THEMES_KEY = "atrium.cardThemes";
const cardThemesStandardStored = () => /^(standard|plain)$/.test(localStorage.getItem(CARD_THEMES_KEY) || "");
let cardThemesPlain = cardThemesStandardStored();

function setCardThemes(v) {
  cardThemesPlain = v === "standard";
  try { localStorage.setItem(CARD_THEMES_KEY, cardThemesPlain ? "standard" : "custom"); } catch (e) {}
  applyCardThemes();
}

// The attached terminal takes its new palette live, as `previewTheme` does, then the lists and cards redraw.
function applyCardThemes() {
  const box = document.getElementById("s-cardthemes");
  if (box) box.value = cardThemesPlain ? "standard" : "custom";
  if (typeof term !== "undefined" && term && termTask) {
    const th = themeFor(termTask);
    term.options.theme = th;
    paintPaneBg(th);
  }
  repaintWearers();
  if (typeof chatPaint === "function") chatPaint();
}
prefLive(CARD_THEMES_KEY, () => {
  cardThemesPlain = cardThemesStandardStored();
  applyCardThemes();
});

// Three switches for rows in the terminals list, per browser. `selected`: the attached row wears its terminal's
// background, on by default. `idle`: every other row wears its theme, on by default. `exited`: an exited row keeps its
// theme under the fade, off by default, whatever `idle` says.
const termWearStored = k => localStorage.getItem("atrium.termWear." + k);
const termWearOn = {
  selected: termWearStored("selected") !== "0",
  idle: termWearStored("idle") !== "0",
  exited: termWearStored("exited") === "1"
};

function toggleTermWear(which, on) {
  termWearOn[which] = !!on;
  try { localStorage.setItem("atrium.termWear." + which, on ? "1" : "0"); } catch (e) {}
  renderTermList();
}
prefLive("atrium.termWear.*", key => {
  for (const k of Object.keys(termWearOn)) {
    if (key !== null && key !== "atrium.termWear." + k) continue;
    const v = termWearStored(k);
    termWearOn[k] = k === "selected" || k === "idle" ? v !== "0" : v === "1";
    const box = document.getElementById("s-termwear-" + k);
    if (box) box.checked = termWearOn[k];
  }
  renderTermList();
});

// What a row in the terminals list wears: `{cls, style}`, both empty for a row drawn in the skin's colours.
function termWear(t, on, cold) {
  if (on) {
    if (!termWearOn.selected) return { cls: " bare", style: "" };
    // The selected row alone keeps `--tabbg`. With the idle rows worn too, it
    // wears the full palette and the frame says which one it is.
    return termWearOn.idle ? wearFor(t) || NO_WEAR : NO_WEAR;
  }
  return (cold ? termWearOn.exited : termWearOn.idle) && wearFor(t) || NO_WEAR;
}

const NO_WEAR = { cls: "", style: "" };

// Sets the skin's variables on the card itself, so its chips, star, timer and edge all take the terminal's colours with
// no rule of their own. Every text colour is held to 4.5:1 (WCAG AA) against its surface, by moving it toward white or
// black.
const CARD_TEXT_FLOOR = 4.5;

let cardWearCache = new WeakMap();

// The style and class a card is drawn with, or null with the setting off or a
// theme whose colours cannot be read.
function cardWear(t) {
  return cardColors ? wearFor(t) : null;
}

// The card details dialog's palette: the card's own theme, or the one it is tinted from, worn whether or not it is
// running, since a dormant card is still that card. Null for a card with no colour, or with card themes off.
function detailWear(t) {
  const th = themeSource(t) || termInheritedTheme(t);
  return th ? wearOf(th) : null;
}

// Cached per theme object, so a list of a hundred rows in five themes works
// out five palettes.
function wearFor(t) {
  const th = themeSource(t);
  if (!th) return null;
  if (!cardWearCache.has(th)) cardWearCache.set(th, wearOf(th));
  return cardWearCache.get(th);
}

function wearOf(th) {
  const bg = hexRGB(th.background);
  const fg0 = hexRGB(th.foreground);
  if (!bg || !fg0) return null;
  const pick = (name, fallback) => hexRGB(th[name]) || fallback;
  const fg = legible(fg0, bg);
  const accent = pick("cursor", fg);
  const title = legible(accent, bg);
  const warn = legible(pick("yellow", fg), bg, 0.14);
  const teal = legible(pick("cyan", pick("green", fg)), bg, 0.10);
  const path = legible(pick("blue", fg), bg, 0.14);
  const red = pick("red", fg);
  const hi = legible(title, bg, 0.14);
  // The recess behind fields and the dialog foot is the panel moved away from the text, never the skin's own, so the
  // text keeps at least its contrast against the panel.
  const dark = contrastRGB({ r: 255, g: 255, b: 255 }, bg) >= contrastRGB({ r: 0, g: 0, b: 0 }, bg);
  const sink = mixRGB(dark ? { r: 0, g: 0, b: 0 } : { r: 255, g: 255, b: 255 }, bg, dark ? 0.35 : 0.5);
  const vars = {
    "--sink-rgb": rgbList(sink),
    "--card-0": rgbHex(bg), "--card-1": rgbHex(bg),
    "--head": rgbHex(title), "--body": rgbHex(fg), "--label": rgbHex(fg),
    "--dim": rgbHex(legible(mixRGB(fg, bg, 0.8), bg)),
    "--dimmest": rgbHex(legible(mixRGB(fg, bg, 0.65), bg)),
    "--stroke": rgbaOf(fg, 0.22), "--stroke-dim": rgbaOf(fg, 0.14), "--stroke-dim-rgb": rgbList(fg),
    "--chip": rgbaOf(sink, 0.7), "--chip-rgb": rgbList(fg), "--hairline": rgbaOf(fg, 0.10),
    "--lift": rgbaOf(fg, 0.07), "--blue": rgbHex(accent),
    "--warn": rgbHex(warn), "--warn-rgb": rgbList(warn),
    "--warn-bg": rgbaOf(warn, 0.14), "--warn-stroke": rgbaOf(warn, 0.4),
    "--teal": rgbHex(teal), "--teal-rgb": rgbList(teal),
    "--path": rgbHex(path), "--path-rgb": rgbList(path),
    "--danger": rgbHex(red), "--danger-rgb": rgbList(red),
    "--danger-text": rgbHex(legible(red, bg, 0.24)),
    "--chip-accent": rgbaOf(hi, 0.14), "--chip-accent-stroke": rgbaOf(hi, 0.4),
    "--chip-accent-text": rgbHex(hi)
  };
  return {
    cls: " worn",
    style: Object.keys(vars).map(k => k + ":" + vars[k]).join(";")
  };
}

// `c` moved toward white or black until it reads at the floor against `bg`, plain and under a wash of `c` at `wash`
// opacity, which is what a chip is.
function legible(c, bg, wash) {
  const away = contrastRGB({ r: 255, g: 255, b: 255 }, bg) >= contrastRGB({ r: 0, g: 0, b: 0 }, bg)
    ? { r: 255, g: 255, b: 255 } : { r: 0, g: 0, b: 0 };
  let out = c;
  for (let i = 0; i <= 20; i++) {
    out = mixRGB(away, c, i / 20);
    const under = wash ? mixRGB(out, bg, wash) : bg;
    // A tenth over the floor, because the browser composites the wash in its
    // own rounding and a colour at exactly 4.50 here measured 4.49 there.
    if (contrastRGB(out, under) >= CARD_TEXT_FLOOR + 0.1) return out;
  }
  return away;
}

function hexRGB(s) {
  const m = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(String(s || "").trim());
  if (!m) return null;
  const h = m[1].length === 3 ? m[1].replace(/./g, "$&$&") : m[1];
  return { r: parseInt(h.slice(0, 2), 16), g: parseInt(h.slice(2, 4), 16), b: parseInt(h.slice(4, 6), 16) };
}

function rgbHex(c) {
  return "#" + [c.r, c.g, c.b].map(v => Math.round(v).toString(16).padStart(2, "0")).join("");
}

function rgbList(c) { return [c.r, c.g, c.b].map(Math.round).join(","); }

function rgbaOf(c, a) { return "rgba(" + rgbList(c) + "," + a + ")"; }

// `a` weighted by `w`, the rest `b`.
function mixRGB(a, b, w) {
  return { r: a.r * w + b.r * (1 - w), g: a.g * w + b.g * (1 - w), b: a.b * w + b.b * (1 - w) };
}

function contrastRGB(a, b) {
  const lum = c => ["r", "g", "b"].reduce((sum, k, i) => {
    const s = Math.round(c[k]) / 255;
    const v = s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
    return sum + v * [0.2126, 0.7152, 0.0722][i];
  }, 0);
  const la = lum(a), lb = lum(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

// The mark a card wears on a desktop notification, asked for in a prompt because the terminal cog offers it too.
async function pickIcon(id, current) {
  const pick = await askUser({
    title: "notification icon",
    body: "One character, or an emoji. Shown on desktop notifications from " +
          "this card, and remembered on it, so it is the same tomorrow and in " +
          "another browser. Windows draws it small: a single bold glyph reads, " +
          "a word does not.",
    input: true,
    value: current || "",
    placeholder: "empty means the atrium mark",
    buttons: [{ label: "cancel", value: null }, { label: "use it", value: true, style: "go" }]
  });
  if (pick === null) return;
  try {
    await patchTask(id, { icon: String(pick).trim() });
  } catch (e) {
    toast("that did not stick", e.message);
    return;
  }
  refresh();
}

// Tries a theme on the running terminal, in the board's floating panel (`openLab`). Nothing is written until `use it`,
// and escape puts back what was there.

function pickTheme() {
  if (!termTask) return;
  const t = termTask;
  const before = t.theme || "";
  const key = repoKeyOf(t);
  const mine = repoColors.get();
  const falls = key && mine.repos[key] ? "repo colour: " + mine.repos[key]
    : mine.default ? "default colour: " + mine.default : "plain";
  const answers = [{ label: "this card", go: true, act: name => keepTheme(name) }];
  if (key) answers.push({ label: "every card in " + key, act: name => keepRepoTheme(name, key) });
  openLab({
    id: "theme", title: "how this terminal looks", value: before,
    // Rebuilt each time, so the list follows a theme brought, edited or deleted somewhere else.
    options: themeOptionsWith(before, falls),
    preview: previewTheme, cancel: () => previewTheme(before),
    answers,
    // The card as the board draws it and a terminal sample, in whatever is selected.
    show: name => ({ palette: themeNamed(name) || themeNamed(repoColorName(t)), task: t })
  });
}

// Every card in a repo: the repo's entry in the card colours, and this card's own choice dropped if it has one, since
// that would still win over what was just picked for the whole repo.
async function keepRepoTheme(name, key) {
  if (!termTask) return;
  const t = termTask;
  const was = t.theme || "";
  const next = repoColors.get();
  if (name) next.repos[key] = name; else delete next.repos[key];
  try {
    await repoColors.set(next);
    if (was) await patchTask(t.id, { theme: "" });
  } catch (e) {
    toast("that did not stick", e.message);
    previewTheme(was);
    return;
  }
  if (was) {
    t.theme = "";
    const card = cardRows.get(t.id);
    if (card) card.theme = "";
  }
  themePreview = null;
  repaintWearers();
  toast("theme set", key + (name ? ": " + name : ": back to the default"));
}

// Applied to the running terminal live, and to everything else that wears the card's theme. The name is held in
// `themePreview`, in memory only and for this card only, and `themeFor` answers it. The saved name clears it.
function previewTheme(name) {
  if (!term || !termTask) return;
  const was = themePreview;
  themePreview = name === (termTask.theme || "") ? null : { id: termTask.id, name };
  const t = themeFor(termTask);
  term.options.theme = t;
  paintPaneBg(t);
  if ((was && was.name) !== (themePreview && themePreview.name)) repaintWearers();
}

// The lists redrawn from `themeFor`, then the bridge and the pane frame, which copy the attached row's computed
// colours.
async function repaintWearers() {
  await repaintLists();
  placeTabBridge();
}

// The pane is going, or going to another card, and a preview ends with it. Queued, because this is called from inside a
// refresh.
function dropThemePreview() {
  closeLab("theme");
  if (!themePreview) return;
  themePreview = null;
  refreshSoon();
}

// The pane takes the terminal's background, because xterm paints whole cells and leaves a strip at the edge. Claude
// Code paints its prompt band in truecolor grey and its dim text with SGR 2, which no palette reaches, so the output is
// rewritten on the way in.
const TERM_INK_BAND = "48;2;55;55;55";

// The text colour the floor leaves, a band that reads under it and a faint text that clears the floor, as "r;g;b".
function termInk(th) {
  const bg = hexRGB(th && th.background), fg0 = hexRGB(th && th.foreground);
  if (!bg || !fg0) return null;
  const fg = legible(fg0, bg);
  const ok = CARD_TEXT_FLOOR + 0.1;
  let band = null;
  for (let w = 0.14; w >= 0.05 && !band; w -= 0.01) {
    const x = mixRGB(fg, bg, w);
    if (contrastRGB(fg, x) >= ok) band = x;
  }
  if (!band) band = mixRGB(fg.r + fg.g + fg.b > bg.r + bg.g + bg.b ? { r: 0, g: 0, b: 0 } : { r: 255, g: 255, b: 255 }, bg, 0.2);
  let faint = fg;
  for (let w = 0.3; w <= 1; w += 0.05) {
    const x = mixRGB(fg, bg, w);
    if (contrastRGB(x, bg) >= ok) { faint = x; break; }
  }
  return { band: rgbList(band).replace(/,/g, ";"), faint: rgbList(faint).replace(/,/g, ";") };
}

// `s` with the band and the faint rewritten. `st.on` is whether a faint run is open, so the 22 that closes it also
// restores the foreground and a 22 that only ends bold is left alone.
function termInkText(s, st) {
  return s.replace(/\x1b\[([0-9;]*)m/g, (m, p) => {
    if (p === "2") { st.on = true; return "\x1b[38;2;" + st.faint + "m"; }
    if (p === "22" && st.on) { st.on = false; return "\x1b[22;39m"; }
    if (p === "" || p === "0" || p === "39") st.on = false;
    const q = p.replace(/(^|;)48;2;55;55;55(?=;|$)/, "$148;2;" + st.band);
    return q === p ? m : "\x1b[" + q + "m";
  });
}

// An escape sequence cut by the end of a frame is held in `st.tail` and finished by the next, so a band split across two
// frames is still rewritten.
function termInkMap(d, st) {
  if (!st.band) return d;
  let s = d;
  if (typeof d !== "string") {
    s = "";
    for (let i = 0; i < d.length; i += 8192) s += String.fromCharCode.apply(null, d.subarray(i, i + 8192));
  }
  const had = st.tail;
  s = had + s;
  const cut = /\x1b(?:\[[0-9;]*)?$/.exec(s);
  st.tail = cut ? cut[0] : "";
  if (cut) s = s.slice(0, cut.index);
  const out = termInkText(s, st);
  if (typeof d === "string") return out;
  if (out === s && !had && !st.tail) return d;
  const b = new Uint8Array(out.length);
  for (let i = 0; i < out.length; i++) b[i] = out.charCodeAt(i);
  return b;
}

// Installed once per terminal, so every write site is covered: the live socket, a kept terminal and the replay.
function termInkSet(t, theme) {
  if (typeof t.write !== "function") return;
  if (!t._atriumInk) {
    const raw = t.write.bind(t), st = { band: "", faint: "", on: false, tail: "" };
    t._atriumInk = st;
    t.write = (d, cb) => raw(termInkMap(d, st), cb);
  }
  const ink = termInk(theme);
  t._atriumInk.band = ink ? ink.band : "";
  t._atriumInk.faint = ink ? ink.faint : "";
}

// Every theme gets the contrast floor, because Claude Code's dim greys are tuned for one background.
function paintPaneBg(theme) {
  const pane = document.getElementById("term-pane");
  if (!pane) return;
  const bg = (theme && theme.background) || "";
  if (term) { term.options.minimumContrastRatio = CARD_TEXT_FLOOR; termInkSet(term, theme); }
  // A theme goes on and comes off as one thing, or a pane with nothing attached mixes a dead theme's colours with the
  // board's. The class is the switch every one of those rules reads.
  pane.classList.toggle("themed", !!bg);
  // Whether a session is attached, on the layout, because on a phone the list fills the screen until one is.
  const bare = document.getElementById("term-layout");
  if (bare) bare.classList.toggle("has-term", !!bg);
  if (!bg) {
    ["--term-bg", "--term-fg", "--term-edge", "--term-line",
     "--term-thumb", "--term-thumb-hi"].forEach(v => pane.style.removeProperty(v));
    if (bare) {
      bare.style.removeProperty("--term-line");
      bare.style.removeProperty("--term-thumb-hi");
    }
    return;
  }
  // The pane's own outline, from the same source as the row's `--tabc`.
  pane.style.setProperty("--term-edge", theme.cursor || theme.foreground || "");
  pane.style.setProperty("--term-bg", bg);
  // The scrollbar too, in `selectionBackground`, which every theme defines and which reads against its background.
  pane.style.setProperty("--term-thumb", theme.selectionBackground || theme.foreground || "");
  pane.style.setProperty("--term-thumb-hi", theme.cursor || theme.foreground || "");
  // The drawer's chrome too, because it sits on the theme's background.
  pane.style.setProperty("--term-fg", theme.foreground || "");
  pane.style.setProperty("--term-line", theme.selectionBackground || theme.foreground || "");

  // And on the layout, for the drag handle beside the pane.
  const lay = document.getElementById("term-layout");
  if (lay) {
    lay.style.setProperty("--term-line", theme.selectionBackground || theme.foreground || "");
    lay.style.setProperty("--term-thumb-hi", theme.cursor || theme.foreground || "");
  }
}

// Answered by `use it`, which is `keepLab` calling this with the name chosen.
// Not by blur: see `openLab`.
async function keepTheme(name) {
  if (!termTask) return;
  const was = termTask.theme || "";
  try {
    await patchTask(termTask.id, { theme: name });
  } catch (e) {
    toast("that did not stick", e.message);
    previewTheme(was);
    return;
  }
  termTask.theme = name;
  // Saved, so the card's own theme answers now. It goes into the card map here, because the `task` event may not have
  // arrived.
  const card = cardRows.get(termTask.id);
  if (card) card.theme = name;
  themePreview = null;
  repaintWearers();
  toast("theme set", name || "back to the project's own");
}

// Bringing a theme, and editing one. An edit is shared: every card wearing that name gets it, in every browser.

// Which theme the editor loaded, so save knows whether the name in the box is a
// rename or the same theme again.
let themeEditFrom = "";

// What the attached terminal wore before the editor opened. The editor paints it live, so closing without saving has to
// put it back.
let themeEditRestore = null;

function openThemeEditor(name) {
  const dlg = document.getElementById("theme");
  if (!dlg) return;
  const pick = document.getElementById("th-pick");
  // From the merged table, so editing a shipped theme starts from its colours.
  pick.innerHTML = themeOptionsHTML(name || "");
  pick.value = themeNamed(name) ? name : "";
  themeEditRestore = term ? term.options.theme : null;
  editTheme(pick.value);
  if (!dlg.open) dlg.showModal();
}

// Loads one theme's colours into the boxes. An empty name is a blank theme.
function editTheme(name) {
  themeEditFrom = name || "";
  const nameBox = document.getElementById("th-name");
  if (nameBox) nameBox.value = themeEditFrom;
  fillThemeSlots(themeNamed(name) || {});
  const del = document.getElementById("th-delete");
  // Only a brought theme can be deleted. A shipped one is in the build and the
  // button would be a control that fails on press.
  if (del) del.hidden = !(themeEditFrom && (themeEditFrom in BROUGHT_THEMES));
  paintThemeSample();
}

// The boxes, drawn from the daemon's list of slots. The swatch and the hex stay in step both ways. An empty required
// slot is seeded with the background or the foreground, so a new theme is legible at once.
function fillThemeSlots(palette) {
  const grid = document.getElementById("th-colours");
  if (!grid) return;
  // A page that could not reach the daemon has no slots, so use the shipped `atrium` theme's field names. Saving still
  // goes through the daemon's validator.
  const slots = THEME_SLOTS.length
    ? THEME_SLOTS
    : Object.keys(TERM_THEMES["active-work"]).map(n => ({ name: n, required: false }));
  grid.innerHTML = slots.map(s => {
    const v = String(palette[s.name] || "");
    // The swatch input has no empty state and shows black, so it gets a stand-in. The text box stays empty, which is
    // what is saved.
    const swatch = v || (s.name === "background" ? "#000000" : "#cccccc");
    return `<div class="thslot">
      <label for="th-c-${esc(s.name)}" data-tip="${esc(s.name)}${s.required ? "" : ", optional"}"
        >${esc(s.name)}${s.required ? "" : " ?"}</label>
      <input type="color" id="th-s-${esc(s.name)}" data-slot="${esc(s.name)}"
        value="${esc(swatch)}">
      <input type="text" id="th-c-${esc(s.name)}" data-slot="${esc(s.name)}" spellcheck="false"
        maxlength="7" placeholder="${s.required ? "#1a2b3c" : "optional"}" value="${esc(v)}">
    </div>`;
  }).join("");

  // The slot name comes back through the DOM and not an inline handler, because HTML escaping is not JavaScript
  // escaping.
  grid.querySelectorAll('input[type="color"]').forEach(el =>
    el.addEventListener("input", () => themeSwatch(el.dataset.slot, el.value)));
  grid.querySelectorAll('input[type="text"]').forEach(el =>
    el.addEventListener("input", () => themeHex(el.dataset.slot, el.value)));
}

// The swatch moved, so the hex follows it.
function themeSwatch(name, value) {
  const box = document.getElementById("th-c-" + name);
  if (box) box.value = String(value || "").toLowerCase();
  themeEdited();
}

// The swatch follows a typed hex once it is a colour. A partial value only marks the box.
function themeHex(name, value) {
  const v = String(value || "").trim().toLowerCase();
  const box = document.getElementById("th-c-" + name);
  const good = /^#[0-9a-f]{6}$/.test(v);
  if (box) box.classList.toggle("bad", !!v && !good);
  if (good) {
    const sw = document.getElementById("th-s-" + name);
    if (sw) sw.value = v;
  }
  themeEdited();
}

// Repaints the block and the live terminal. Half-typed colours are dropped, because xterm throws on them.
function themeEdited() {
  paintThemeSample();
  if (!term) return;
  const typed = readThemeSlots(), p = {};
  for (const k in typed) {
    const c = okColour(typed[k], "");
    if (c) p[k] = c;
  }
  if (!p.background || !p.foreground) return;
  term.options.theme = p;
  paintPaneBg(p);
}

// The boxes, back as a palette. Empty stays empty: an absent optional colour is
// a thing the board fills in for itself and is not the same as black.
function readThemeSlots() {
  const out = {};
  document.querySelectorAll('#th-colours input[type="text"]').forEach(el => {
    const v = String(el.value || "").trim().toLowerCase();
    if (v) out[el.dataset.slot] = v;
  });
  return out;
}

// A colour is six hex digits here too. These come from a text box and go into a `style` attribute, and `esc` does not
// stop a second declaration.
function okColour(v, fallback) {
  return /^#[0-9a-f]{6}$/.test(String(v || "").toLowerCase()) ? String(v).toLowerCase() : fallback;
}

// One preview for the theme editor, the card colours settings and the picker panel: a row drawn by `cardHTML` over a
// terminal sample, with no handlers. `palette` is a theme, or null for the skin's own look.
const SHOWCASE_TASK = { id: "preview", display_title: "fix the flaky retry test", rank: 0, state: "running", status: "running" };

function themeShowcaseHTML(palette, task) {
  const wear = palette ? wearOf(palette) : null;
  let card = "";
  try { card = cardHTML(task || SHOWCASE_TASK, wear); } catch (e) { card = ""; }
  for (let prev = null; prev !== card;) {
    prev = card;
    card = card.replace(/\s(?:onclick|oncontextmenu|data-id|data-rank)="[^"]*"/g, "");
  }
  const term = palette || plainTheme();
  return `<div class="tshow-card">${card}</div>` +
    `<div class="thsample tshow-term" style="background:${okColour(term.background, "#000000")};` +
    `color:${okColour(term.foreground, "#cccccc")};--sel-bg:${okColour(term.selectionBackground, "#444444")};` +
    `--sel-fg:${okColour(term.selectionForeground, okColour(term.foreground, "#cccccc"))}">${themeSampleHTML(term)}</div>`;
}

function paintShowcase(el, palette, task) {
  if (el) el.innerHTML = themeShowcaseHTML(palette, task);
}

// The sample's lines, from whatever colours the palette has. A colour that is missing or not six hex digits falls back to
// the foreground, which is what a terminal does for one it was not given.
function themeSampleHTML(p) {
  const bg = okColour(p.background, "#000000"), fg = okColour(p.foreground, "#cccccc");
  // A slot the theme leaves null is drawn by xterm in its own default, so the sample shows that and not the foreground.
  const xtermDefault = { brightBlack: "#666666", brightWhite: "#ffffff" };
  const at = (n, fb) => okColour(p[n], xtermDefault[n] || fb);
  const block = n => `<span class="sw" style="color:${at(n, fg)}">&#9608;</span>`;
  const row = names => names.map(block).join("");
  const say = (n, s) => `<span style="color:${at(n, fg)}">${esc(s)}</span>`;
  return say("green", "you@atrium") + ":" + say("blue", "~/src/atrium") +
    say("magenta", " (main)") + "$ git status -sb\n" +
    "## fix/retry-test\n" +
    say("green", " M internal/store/retry.go") + "\n" +
    say("red", "?? internal/store/retry_test.go") + "\n" +
    say("green", "you@atrium") + ":" + say("blue", "~/src/atrium") + "$ go test\n" +
    "ok  " + say("cyan", "internal/store") + "\t" + say("yellow", "0.41s") + "\n" +
    say("red", "FAIL") + "  internal/api\tsee " + say("brightBlue", "the log") + "\n" +
    say("yellow", "warning:") + " 2 tests skipped\n" +
    `<b>${say("red", "error:")}</b> connection refused\n` +
    say("red", "- timeout := 1 * time.Second") + "\n" +
    say("green", "+ timeout := 5 * time.Second") + "\n" +
    `<span style="color:${at("brightBlue", fg)};text-decoration:underline">https://ci.example.com/run/4412</span>\n` +
    "<b>bold</b> <u>underline</u> <i>italic</i> " + say("brightBlack", "dim status text") + "\n" +
    row(["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"]) + "\n" +
    row(["brightBlack", "brightRed", "brightGreen", "brightYellow",
         "brightBlue", "brightMagenta", "brightCyan", "brightWhite"]) + "\n" +
    `<span style="background:${at("selectionBackground", fg)};` +
    `color:${at("selectionForeground", bg)}">selected text</span>\n` +
    say("green", "you@atrium") + ":" + say("blue", "~/src/atrium") + "$ " +
    `<span style="background:${at("cursor", fg)};color:${bg}">&nbsp;</span>`;
}

// The editor's: painted from the boxes as they change.
function paintThemeSample() {
  const el = document.getElementById("th-sample");
  if (!el) return;
  const p = readThemeSlots(), good = {};
  for (const k in p) { const c = okColour(p[k], ""); if (c) good[k] = c; }
  const task = typeof termTask !== "undefined" && termTask ? termTask
    : (typeof lastTasks !== "undefined" && lastTasks[0]) || null;
  paintShowcase(el, good.background && good.foreground ? good : null, task);
}

async function saveTheme() {
  const name = String(document.getElementById("th-name").value || "").trim().toLowerCase();
  if (!name) {
    tellUser("atrium", "give it a name first. that is how a card asks for it.");
    return;
  }
  let saved;
  try {
    saved = await api("/v1/themes/" + encodeURIComponent(name), {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(readThemeSlots())
    });
  } catch (e) {
    // The daemon's refusal names the slot and the value, which is the whole
    // use of it. Shown rather than summarised.
    tellText("atrium", e.message);
    return;
  }
  await loadThemes();
  // Applied again from the table, so the screen shows what was stored, including what the daemon normalised.
  themeEditRestore = null;
  if (termTask) previewTheme(termTask.theme || "");
  editTheme(saved.name);
  toast("theme saved", saved.name === themeEditFrom
    ? saved.name
    : saved.name + ". pick it on a terminal to use it");
}

async function removeTheme() {
  const name = themeEditFrom;
  if (!name) return;
  const sure = await askUser({
    title: "delete " + name,
    body: (name in TERM_THEMES)
      ? "Yours goes and atrium's own " + name + " comes back. Cards set to it keep the name."
      : "Cards set to it keep the name and fall back to their project's colour.",
    buttons: [{ label: "keep it", value: null }, { label: "delete", value: true, style: "no" }]
  });
  if (!sure) return;
  try {
    await api("/v1/themes/" + encodeURIComponent(name), { method: "DELETE" });
  } catch (e) {
    tellText("atrium", e.message);
    return;
  }
  await loadThemes();
  themeEditRestore = null;
  if (termTask) previewTheme(termTask.theme || "");
  editTheme(name in TERM_THEMES ? name : "");
  toast("theme deleted", name);
}

// A settings.json off disk, read here rather than uploaded, so the same route
// handles a paste and a file and there is one thing to get right.
function themeFilePicked(input) {
  const file = input.files && input.files[0];
  input.value = "";
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    document.getElementById("th-import").value = String(reader.result || "");
    bringThemes();
  };
  reader.readAsText(file);
}

async function bringThemes() {
  const box = document.getElementById("th-import");
  const text = String(box.value || "").trim();
  if (!text) {
    tellUser("atrium", "paste a windows terminal settings.json, or pick the file.");
    return;
  }
  const force = document.getElementById("th-force").checked;
  let out;
  try {
    out = await api("/v1/themes/import" + (force ? "?force=1" : ""), {
      method: "POST", headers: { "Content-Type": "application/json" }, body: text
    });
  } catch (e) {
    tellText("atrium", e.message);
    return;
  }
  await loadThemes();
  const got = out.imported || [], kept = out.kept || [];
  // Says what was skipped and why, not only a count.
  if (got.length) {
    box.value = "";
    editTheme(got[0]);
  }
  const lines = kept.map(k => k.name + ": " + k.why).join("\n");
  if (!got.length) {
    tellText("atrium", "nothing was brought in.\n\n" + (lines || "no scheme in that was usable."));
    return;
  }
  toast(got.length + " theme" + (got.length === 1 ? "" : "s") + " brought in",
    got.slice(0, 4).join(", ") + (got.length > 4 ? " and more" : "") +
    (kept.length ? ". " + kept.length + " skipped" : ""));
  if (kept.length) tellText("atrium", "brought in: " + got.join(", ") + "\n\nskipped:\n" + lines);
}

// Closing without saving puts the terminal back. `close` fires for every way out, escape included.
(() => {
  const dlg = document.getElementById("theme");
  if (!dlg) return;
  dlg.addEventListener("close", () => {
    if (!themeEditRestore) return;
    if (term) {
      term.options.theme = themeEditRestore;
      paintPaneBg(themeEditRestore);
    }
    themeEditRestore = null;
  });
})();

// A nested child with no colour of its own wears its launcher's theme, lightened (darkened on a light one). Shared by the
// desktop terminal list and the phone card list.
const TERM_SHADE = 0.1;
function termTintOf(inherit) {
  const own = hexRGB(inherit.background);
  if (!own) return null;
  const light = 0.299 * own.r + 0.587 * own.g + 0.114 * own.b > 150;
  const layer = light ? { r: 0, g: 0, b: 0 } : { r: 255, g: 255, b: 255 };
  return Object.assign({}, inherit, { background: rgbHex(mixRGB(layer, own, TERM_SHADE)) });
}

// The tint a nested child wears, from its nearest coloured launcher as `termNest` nests it, so its pane matches its row.
function termInheritedTheme(t) {
  const list = typeof lastTasks === "undefined" || !lastTasks ? [] : lastTasks;
  const byBare = new Map(list.map(c => [bareId(c.id), c]));
  const seen = new Set();
  let depth = 1;
  for (let c = byBare.get(bareId(t.id)) || t; c && nestsUnderLauncher(c) && !c.pinned && !seen.has(c.id);) {
    seen.add(c.id);
    const up = launcherOf(c, list, byBare);
    const own = up && themeSource(up);
    if (own) {
      let th = own;
      for (let i = 0; i < depth; i++) th = termTintOf(th);
      return th;
    }
    c = up;
    depth++;
  }
  return null;
}

function termRowWear(t, inherit) {
  // A row drawn with no parent passed in still wears what its pane wears: `themeFor` tints a nested card from its launcher.
  const tint = themeSource(t) ? null : inherit ? termTintOf(inherit) : termInheritedTheme(t);
  const given = themeSource(t) || tint;
  const th = given || themeFor(t);
  const on = typeof termTask !== "undefined" && !!termTask && t.id === termTask.id;
  const wear = tint ? ((termCold(t) && !dormantOn(t) ? termWearOn.exited : termWearOn.idle) ? wearOf(tint) || NO_WEAR : NO_WEAR)
    : given ? termWear(t, on, termCold(t) && !dormantOn(t)) : on ? { cls: " plain", style: "" } : NO_WEAR;
  return { cls: wear.cls, vars: (given ? `--tabc:${th.cursor || th.foreground};` : "") + `--tabbg:${th.background}` +
    (tint ? `;--tabedge:${tint.cursor || tint.foreground}` : "") + (wear.style ? ";" + wear.style : "") };
}
