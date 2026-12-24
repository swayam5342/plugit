// Every section opens the same way: the heading on the left five columns, its lead on the right six.
export default function SectionHead({ id, title, lead }) {
  return (
    <div className="grid sec-head">
      <h2 id={id} className="span-5">{title}</h2>
      <p className="span-6 start-7 t-lead">{lead}</p>
    </div>
  );
}
