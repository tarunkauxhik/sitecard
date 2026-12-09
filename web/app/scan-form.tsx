"use client";

import { useRouter } from "next/navigation";
import { type FormEvent, useRef, useState } from "react";
import { ApiError, NETWORK_MESSAGE, scanReportPath, startScan } from "@/lib/api";

export function ScanForm() {
  const router = useRouter();
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const url = String(new FormData(e.currentTarget).get("url") ?? "").trim();
    if (!url) {
      setError("Enter a website address, like example.com.");
      input.current?.focus();
      return;
    }
    setBusy(true);
    setError("");
    try {
      router.push(scanReportPath(await startScan(url)));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : NETWORK_MESSAGE);
      setBusy(false);
      input.current?.focus();
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="mt-8">
      <label htmlFor="url" className="block font-medium">
        Website address
      </label>
      <div className="mt-2 flex flex-col gap-3 sm:flex-row">
        {/* type="url" would reject "github.com" without a scheme; the api accepts it. */}
        <input
          ref={input}
          id="url"
          name="url"
          type="text"
          inputMode="url"
          autoComplete="url"
          autoCapitalize="none"
          spellCheck={false}
          placeholder="example.com"
          aria-invalid={error ? true : undefined}
          aria-describedby="url-error"
          className="min-h-11 flex-1 rounded-none border border-ink bg-paper px-3 font-mono text-base placeholder:text-muted"
        />
        <button
          type="submit"
          disabled={busy}
          className="min-h-11 cursor-pointer bg-accent px-6 font-semibold text-on-accent disabled:cursor-not-allowed disabled:opacity-60"
        >
          {busy ? "Starting…" : "Scan"}
        </button>
      </div>
      <p id="url-error" aria-live="polite" className="mt-2 min-h-6 text-critical">
        {error}
      </p>
    </form>
  );
}
