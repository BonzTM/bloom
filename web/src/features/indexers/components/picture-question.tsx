import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { ApiError, type PictureToRead } from "../../../lib/api/errors.js";
import type { SiteSetting } from "../api/indexer-schemas.js";

// The name of the field for what a person has read.
export const PICTURE_ANSWER = "picture_answer";

// The picture that a site wants a person to read, when that is what the check ended with.
export function pictureOf(error: unknown): PictureToRead | undefined {
  return error instanceof ApiError ? error.picture : undefined;
}

// Another picture can help after these. Nothing else is wrong with what was entered.
export function wantsNewPicture(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.siteCheck?.reason === "login_or_picture_refused" ||
      error.siteCheck?.reason === "picture_unusable")
  );
}

// The code of an app works once, as the server knows it by the same name.
export function codeOfApp(
  settings: readonly SiteSetting[],
): SiteSetting | undefined {
  return settings.find(({ name }) => /^2fa_?code$/i.test(name));
}

type PictureQuestionProps = Readonly<{
  picture: PictureToRead;
  // What the form also asks for anew, or nothing.
  code?: SiteSetting | undefined;
  error?: string | undefined;
  onNewPicture: () => void;
}>;

// The picture with its field. It stands inside of a form, which sends the answer.
export function PictureQuestion(props: PictureQuestionProps): ReactNode {
  // Another picture begins anew.
  return <OnePicture key={props.picture.ticket} {...props} />;
}

function OnePicture({
  picture,
  code,
  error,
  onNewPicture,
}: PictureQuestionProps): ReactNode {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [isBroken, setBroken] = useState(false);
  useEffect(() => {
    input.current?.focus();
  }, []);
  return (
    <div className="picture-question">
      <p>
        The site wants a person to read a picture before it lets Bloom in.
        Nothing was sent yet.
      </p>
      {isBroken ? (
        <p role="alert">Your browser cannot show this picture.</p>
      ) : (
        <>
          <img
            src={`data:${picture.type};base64,${picture.data}`}
            alt="What the site wants you to read"
            onError={() => {
              setBroken(true);
            }}
          />
          <div>
            <label htmlFor={id}>What does the picture show?</label>
            <input
              ref={input}
              id={id}
              name={PICTURE_ANSWER}
              type="text"
              maxLength={100}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              aria-invalid={error !== undefined}
              aria-describedby={`${id}-error ${id}-hint`}
            />
            <p id={`${id}-hint`} className="field-hint">
              {answersLeft(picture.sendings_left)}
              {code === undefined
                ? null
                : ` When your account uses an app, also enter a new code under ${code.label}: the one from before can be over by now.`}
            </p>
            <p id={`${id}-error`} className="field-error">
              {error}
            </p>
          </div>
        </>
      )}
      <button type="button" onClick={onNewPicture}>
        Show a new picture
      </button>
      {/* A browser shows a picture that is cut off without an error, only incomplete. */}
      <p className="field-hint">
        Choose this when you cannot read the picture, or when it is empty. A new
        one costs none of your answers.
      </p>
      <p className="field-hint">
        If you cannot see the picture, there is no other way to sign in at this
        site. Ask somebody else who may change these settings to add or test the
        site, and to read it for you.
      </p>
    </div>
  );
}

// Nobody counts for a site that is not saved yet. Many sites do it themselves.
function answersLeft(left: number): string {
  if (left === 1) {
    return "This is the last answer for these 24 hours. When it is wrong, Bloom sends nothing to this site until then, because many sites lock out who is wrong too often.";
  }
  return left > 1
    ? `${String(left)} answers are left for these 24 hours. Many sites lock out who is wrong too often.`
    : "Look closely: many sites lock out who is wrong a few times.";
}
