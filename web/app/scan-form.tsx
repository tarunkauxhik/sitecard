"use client";

import { useRouter } from "next/navigation";
import { type FormEvent, type MouseEvent, useRef, useState } from "react";
import { ApiError, NETWORK_MESSAGE, scanReportPath, startScan } from "@/lib/api";

export function ScanForm() {
  const router = useRouter();
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  function fillExample(event: MouseEvent<HTMLButtonElement>) {
    const field = input.current;
    if (!field) return;
    field.value = event.currentTarget.value;
    field.focus();
    setError("");
  }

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
      <div className="mt-2 grid gap-x-3 min-[34rem]:grid-cols-[minmax(0,1fr)_auto]">
        <div className="min-w-0">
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
            className="min-h-11 w-full rounded-[6px] border border-muted px-3 text-base placeholder:text-muted"
          />
          <p id="url-error" aria-live="polite" className="mt-2 text-meta text-critical empty:sr-only">
            {error}
          </p>
          <div className="mt-2 flex flex-wrap items-start gap-x-2 text-meta leading-5 text-muted">
            <span>Try</span>
            <button type="button" value="example.com" className="example-host" disabled={busy} onClick={fillExample}>example.com</button>
            <span>or</span>
            <button type="button" value="github.com" className="example-host" disabled={busy} onClick={fillExample}>github.com</button>
          </div>
        </div>
        <button
          type="submit"
          disabled={busy}
          className="primary-button min-w-28 self-start disabled:cursor-wait"
        >
          {busy ? "Scanning…" : "Scan site"}
        </button>
      </div>
    </form>
  );
}
