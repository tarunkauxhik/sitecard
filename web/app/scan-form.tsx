"use client";

import { useRouter } from "next/navigation";
import { type FormEvent, useRef, useState } from "react";
import { ApiError, NETWORK_MESSAGE, scanReportPath, startScan } from "@/lib/api";

const EXAMPLE_HOSTS = ["example.com", "github.com"];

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
    <form onSubmit={onSubmit} noValidate className="mt-6 w-full max-w-[38rem]">
      <label htmlFor="url" className="block font-semibold">
        Website address
      </label>
      <div className="mt-2 grid gap-3 min-[34rem]:grid-cols-[minmax(0,1fr)_auto]">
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
          className="min-h-11 min-w-0 rounded-[6px] border border-muted px-3 text-base placeholder:text-muted"
        />
        <button
          type="submit"
          disabled={busy}
          className="primary-button min-w-28 disabled:cursor-wait"
        >
          {busy ? "Scanning…" : "Scan site"}
        </button>
      </div>
      <p id="url-error" aria-live="polite" className="mt-2 min-h-5 text-meta text-critical">
        {error}
      </p>
      <div className="flex flex-wrap items-center gap-x-2 text-meta text-muted">
        <span>Try</span>
        {EXAMPLE_HOSTS.map((host, index) => (
          <div key={host} className="flex items-center gap-2">
            {index > 0 && <span>or</span>}
            <button type="button" className="min-h-11 min-w-11 font-semibold text-ink underline underline-offset-4" disabled={busy}
              onClick={() => {
                if (!input.current) return;
                input.current.value = host;
                input.current.focus();
                setError("");
              }}>
              {host}
            </button>
          </div>
        ))}
      </div>
    </form>
  );
}
