const theme = matchMedia('(prefers-color-scheme: dark)');
function applyTheme() { document.documentElement.dataset.bsTheme = theme.matches ? 'dark' : 'light'; }
applyTheme();
theme.addEventListener('change', applyTheme);
