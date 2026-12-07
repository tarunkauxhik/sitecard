import { ScanForm } from "./scan-form";

export default function Home() {
  return (
    <>
      <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Check a website</h1>
      <p className="mt-3 max-w-prose text-muted">
        Sitecard checks a site&apos;s security headers and lists what to fix first. More checks are on the way.
      </p>
      <ScanForm />
    </>
  );
}
