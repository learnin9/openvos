import { memo, useEffect, useState } from "react";

// 保留原曲线的控制点，波峰从左到右依次经过各点，相邻线条略微错开。
function wavePath(i: number, phase: number) {
  function y(base: number, delay: number, amplitude: number) {
    const tone = Math.sin(phase - delay - i * .05);
    const overtone = Math.sin(2 * phase - 1.5 * delay + i * .04);
    return (base + amplitude * (tone + .22 * overtone)).toFixed(1);
  }
  return `M -10 ${y(180 + i * 3, 0, 36)} C 100 ${y(400 - i * 7, 1.4, 54)}
    175 ${y(-180 + i * 14, 2.9, 65)} 310 ${y(160 + i * 3, 4.3, 32)}
    S 475 ${y(345 - i * 9, 6, 54)} 510 ${y(82, 7, 32)}`;
}

// 首尾采样同一相位，交给 SVG 在采样点之间连续插值。
function waveCycle(i: number) {
  const steps = 32;
  return Array.from({ length: steps + 1 }, (_, step) =>
    wavePath(i, step * 2 * Math.PI / steps)).join(";");
}

export const LoginWave = memo(function LoginWave() {
  const [animate, setAnimate] = useState(false);
  useEffect(() => {
    const motion = window.matchMedia("(prefers-reduced-motion: no-preference)");
    const update = () => setAnimate(motion.matches);
    // 先让 SVG 进入渲染树，避免 Chromium 将初次播放推迟到下一轮。
    const frame = requestAnimationFrame(update);
    motion.addEventListener("change", update);
    return () => {
      cancelAnimationFrame(frame);
      motion.removeEventListener("change", update);
    };
  }, []);

  return <svg viewBox="0 0 480 340" preserveAspectRatio="none" aria-hidden="true" fill="none" strokeWidth="1.25">
    <defs>
      <linearGradient id="voice-flow" gradientUnits="userSpaceOnUse" x2="480" spreadMethod="repeat">
        <stop stopColor="currentColor" />
        <stop offset=".32" stopColor="#3bc6b1" />
        <stop offset=".59" stopColor="#76f9d6" />
        <stop offset=".68" stopColor="#c1fff0" />
        <stop offset=".8" stopColor="#76f9d6" />
        <stop offset="1" stopColor="currentColor" />
        {animate && <animateTransform attributeName="gradientTransform" type="translate" from="0 0" to="480 0"
          dur="3s" repeatCount="indefinite" />}
      </linearGradient>
    </defs>
    <g stroke="url(#voice-flow)">
      {Array.from({ length: 36 }, (_, i) => <path key={i} d={wavePath(i, 0)} opacity={0.24 + i / 65}>
        {animate && <animate attributeName="d" values={waveCycle(i)} dur="6s" repeatCount="indefinite" />}
      </path>)}
    </g>
  </svg>;
});
