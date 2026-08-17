import type { Metadata } from "next";
import { headers } from "next/headers";
import "./globals.css";

const title = "TYPE RUSH｜重力打字对决";
const description = "注册并匹配真实玩家，在 60 秒房间服权威计时中完成重力单词、积累连击并赢得 1v1 对决。";

export async function generateMetadata(): Promise<Metadata> {
  const requestHeaders = await headers();
  const host = requestHeaders.get("x-forwarded-host") ?? requestHeaders.get("host") ?? "localhost:3000";
  const protocol = requestHeaders.get("x-forwarded-proto") ?? (host.startsWith("localhost") ? "http" : "https");
  const image = `${protocol}://${host}/og.png`;
  return {
    title,
    description,
    openGraph: { title, description, type: "website", images: [{ url: image, width: 1731, height: 909, alt: "TYPE RUSH 重力打字对决" }] },
    twitter: { card: "summary_large_image", title, description, images: [image] },
  };
}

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
