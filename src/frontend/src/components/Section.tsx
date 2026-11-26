import type { ReactNode } from "react";

export function Section({
  title,
  icon,
  children,
  action,
  className = "",
}: {
  title: string;
  icon?: ReactNode;
  children: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <section className={`surface section ${className}`}>
      <header className="section-header">
        <div className="section-heading">
          {icon && <span className="section-icon">{icon}</span>}
          <h2>{title}</h2>
        </div>
        {action}
      </header>
      {children}
    </section>
  );
}
