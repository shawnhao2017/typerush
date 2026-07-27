import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "TYPE RUSH｜重力打字对决",
  description: "与电脑对手进行 90 秒实时抢词赛，在单词跌出屏幕前完整输入，连击并赢得高分。",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="zh-CN">
      <body>{children}</body>
    </html>
  );
}
