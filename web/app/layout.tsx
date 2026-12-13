import type { Metadata } from "next";
import { Outfit, Onest, JetBrains_Mono } from "next/font/google";
import "./globals.css";

const outfit = Outfit({ subsets: ["latin"], weight: ["300", "500"], variable: "--f-outfit", display: "swap" });
const onest = Onest({ subsets: ["latin"], weight: ["400"], variable: "--f-onest", display: "swap" });
const mono = JetBrains_Mono({ subsets: ["latin"], weight: ["400"], variable: "--f-mono", display: "swap" });

export const metadata: Metadata = {
  title: "TF-importium",
  description: "Review, risk-check and import existing cloud infrastructure into Terraform, one verified step at a time.",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" className={`${outfit.variable} ${onest.variable} ${mono.variable}`}>
      <body>{children}</body>
    </html>
  );
}
