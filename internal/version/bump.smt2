; Proofs about version.Bump and Version.LessThan, for every uint64 component.
; Each check-sat asks for a counterexample, so "unsat" means the claim is proved.
; TestProofs runs this file, and TestModelMatchesCode ties the model to the Go code.

; A prerelease is absent, "type.N", or anything else. Types are compared as strings, so
; a real number stands for each: 0 for alpha, 1 for beta, 2 for rc. N is unbounded here,
; while the Go int wraps after 2^63-1.
(declare-datatypes ((Pre 0)) (((stable) (typed (type Real) (num Int)) (untyped))))
(define-sort U64 () (_ BitVec 64))
(declare-datatypes ((Ver 0)) (((ver (major U64) (minor U64) (patch U64) (pre Pre)))))
(declare-datatypes ((Kind 0)) (((Patch) (Minor) (Major) (Release) (Prerelease (to Real)))))

(define-fun inc ((n U64)) U64 (bvadd n #x0000000000000001))
(define-fun bump ((k Kind) (v Ver)) Ver
  (match k (
    (Patch (ver (major v) (minor v) (inc (patch v)) stable))
    (Minor (ver (major v) (inc (minor v)) #x0000000000000000 stable))
    (Major (ver (inc (major v)) #x0000000000000000 #x0000000000000000 stable))
    (Release (ver (major v) (minor v) (patch v) stable))
    ((Prerelease t)
      (ite (not ((_ is typed) (pre v))) (ver (major v) (minor v) (inc (patch v)) (typed t 0))
      (ite (= (type (pre v)) t) (ver (major v) (minor v) (patch v) (typed t (+ (num (pre v)) 1)))
        (ver (major v) (minor v) (patch v) (typed t 0))))))))

; Untyped prereleases are only ordered against stable versions here.
(define-fun pre-lt ((a Pre) (b Pre)) Bool
  (or (and (not ((_ is stable) a)) ((_ is stable) b))
      (and ((_ is typed) a) ((_ is typed) b)
           (or (< (type a) (type b)) (and (= (type a) (type b)) (< (num a) (num b)))))))
(define-fun lt ((a Ver) (b Ver)) Bool
  (ite (distinct (major a) (major b)) (bvult (major a) (major b))
  (ite (distinct (minor a) (minor b)) (bvult (minor a) (minor b))
  (ite (distinct (patch a) (patch b)) (bvult (patch a) (patch b))
    (pre-lt (pre a) (pre b))))))

(define-fun is-max ((n U64)) Bool (= n #xffffffffffffffff))
(declare-const v Ver)
(declare-const w Ver)
(declare-const x Ver)
(declare-const k Kind)

(push) (echo "patch, minor and major increase the version")
(assert (or (and (= k Patch) (not (is-max (patch v)))) (and (= k Minor) (not (is-max (minor v))))
            (and (= k Major) (not (is-max (major v))))))
(assert (not (lt v (bump k v)))) (check-sat) (pop)

(push) (echo "release increases a prerelease")
(assert (not ((_ is stable) (pre v))))
(assert (not (lt v (bump Release v)))) (check-sat) (pop)

(push) (echo "a prerelease bump from a stable or untyped version increases it")
(assert (and ((_ is Prerelease) k) (not ((_ is typed) (pre v))) (not (is-max (patch v)))))
(assert (not (lt v (bump k v)))) (check-sat) (pop)

(push) (echo "a prerelease bump to the same or a later type increases the version")
(assert (and ((_ is Prerelease) k) ((_ is typed) (pre v)) (<= (type (pre v)) (to k))))
(assert (not (lt v (bump k v)))) (check-sat) (pop)

(push) (echo "a prerelease bump to an earlier type always decreases the version")
(assert (and ((_ is Prerelease) k) ((_ is typed) (pre v)) (> (type (pre v)) (to k))))
(assert (not (lt (bump k v) v))) (check-sat) (pop)

(push) (echo "release leaves a stable version unchanged")
(assert ((_ is stable) (pre v)))
(assert (distinct (bump Release v) v)) (check-sat) (pop)

(push) (echo "the order is irreflexive and transitive")
(assert (or (lt v v) (and (lt v w) (lt w x) (not (lt v x))))) (check-sat) (pop)

(push) (echo "COUNTEREXAMPLE: every bump increases the version")
(assert (not (lt v (bump k v)))) (check-sat) (pop)
