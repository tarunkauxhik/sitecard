export default function NotFound() {
  return (
    <section>
      <h1 className="page-heading">Page not found</h1>
      {/* eslint-disable-next-line @next/next/no-html-link-for-pages */}
      <a href="/" className="primary-button mt-5">Scan a site</a>
    </section>
  );
}
