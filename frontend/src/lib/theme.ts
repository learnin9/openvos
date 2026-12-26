// 沿用旧版总览的存储键，升级后保留已有选择。
export const themeKey = "openvos-overview-theme";

// 静态页面在首屏绘制前应用偏好，登录检查期间也保持一致。
export const initialThemeScript = `try {
  document.documentElement.dataset.theme = localStorage.getItem("${themeKey}") === "dark" ? "dark" : "light";
} catch {}`;
