import type { Diagnosis } from "./types";

// One diagnosis, laid out the way an engineer reasons: what, why, what was
// ruled out, the evidence, who is affected, how to check, what to do.
export function DiagnosisCard({ d }: { d: Diagnosis }) {
  return (
    <article className={`diag ${d.severity}`}>
      <h2>
        {d.title} <span className={`conf ${d.confidence}`}>{d.confidence} confidence</span>
      </h2>
      <p>{d.explanation}</p>
      {d.ruled_out && d.ruled_out.length > 0 && (
        <>
          <h3>Ruled out</h3>
          <ul>
            {d.ruled_out.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </>
      )}
      {d.impact?.summary && (
        <>
          <h3>Impact</h3>
          <p>{d.impact.summary}</p>
        </>
      )}
      <details>
        <summary>Evidence ({d.evidence.length})</summary>
        <ul>
          {d.evidence.map((x, i) => (
            <li key={i}>
              {x.detail} <code>{x.source}</code>
            </li>
          ))}
        </ul>
      </details>
      {d.verify && d.verify.length > 0 && (
        <>
          <h3>Check by hand</h3>
          <pre>{d.verify.join("\n")}</pre>
        </>
      )}
      <h3>Recommended (you decide; Cartograph does not change the network)</h3>
      <ul>
        {d.recommendations.map((r) => (
          <li key={r}>{r}</li>
        ))}
      </ul>
    </article>
  );
}
