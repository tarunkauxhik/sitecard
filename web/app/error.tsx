"use client";

export default function ErrorPage({ retry }: { retry: () => void }) {
  return (
    <section>
      <h1 className="page-heading">Couldn’t load this page</h1>
      <button type="button" className="primary-button mt-5" onClick={retry}>Try again</button>
    </section>
  );
}
