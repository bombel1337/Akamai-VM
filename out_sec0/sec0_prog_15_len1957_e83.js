function _Rp() {
    v-1 = []
    _Ch = undefined
    v0 = "-1"
    v0[(g("Ch"))] = v0
    try {
        if (!((!(((g("navigator"))["plugins"]))))) {
            v0 = !((!((((g("navigator"))["plugins"])[0]))))
        }
        v-1 = v0 && v-1
        if (v-1) {
            v0 = !((!(((((g("navigator"))["plugins"])[0])[0]))))
        }
        v-1 = v0 && v-1
        if (v-1) {
            v-1 = g("navigator")
            v-1 = v-1["plugins"]
            v-1 = v-1[0]
            v-1 = v-1[0]
            v-1 = v-1["enabledPlugin"]
            v-1 = !(v-1)
            v-1 = !(v-1)
        }
        v-1 = v0 && v-1
        if (v-1) {
            _Rh = undefined
            _j8 = undefined
            v0 = (((((g("navigator"))["plugins"])[0])[0])["enabledPlugin"]) === (((g("navigator"))["plugins"])[0])
            v0[(g("Rh"))] = v0
            if (g("Rh")) {
            } else {
            }
            v2[(g("j8"))] = v2
            v2 = g("j8")
            /* unknown op 249 */
        } else {
            v0 = g("Ch")
            /* unknown op 249 */
        }
    } catch (err) {
        _OT = v0
        v0 = g("Ch")
        /* unknown op 249 */
    } finally {
        /* unknown op 249 */
    }
    /* unknown op 249 */
}
function _fZ() {
    v-1 = []
    _D9 = undefined
    v0 = "-1"
    v0[(g("D9"))] = v0
    if (!((!((g("navigator")))))) {
        v0 = !((!(((g("navigator"))["plugins"]))))
    }
    v-1 = v0 && v-1
    if (v-1) {
        v-1 = g("navigator")
        v-1 = v-1["plugins"]
        v-1 = v-1["refresh"]
        v-1 = !(v-1)
        v-1 = !(v-1)
    }
    v-1 = v0 && v-1
    if (v-1) {
        _bT = undefined
        v0 = ((g("navigator"))["plugins"])["refresh"]
        v0[(g("bT"))] = v0
        try {
            _UT = undefined
            _vN = undefined
            _AT = undefined
            v1 = ((((g("Math"))["floor"])(((((g("Math"))["random"])()) * 1000)))["toString"])()
            v1[(g("UT"))] = v1
            v1 = g("UT")
            v1[(((g("navigator"))["plugins"])["refresh"])] = v1
            v1 = (((g("navigator"))["plugins"])["refresh"]) === (g("UT"))
            v1[(g("vN"))] = v1
            if (g("vN")) {
            } else {
            }
            v2[(g("AT"))] = v2
            v2 = g("bT")
            v2[(((g("navigator"))["plugins"])["refresh"])] = v2
            v2 = g("AT")
            /* unknown op 249 */
        } catch (err) {
            _cG = v1
            if ((((g("navigator"))["plugins"])["refresh"]) !== (g("bT"))) {
                v1 = g("bT")
                v1[(((g("navigator"))["plugins"])["refresh"])] = v1
            }
            v1 = g("D9")
            /* unknown op 249 */
        } finally {
            /* unknown op 249 */
        }
        /* unknown op 249 */
    } else {
        v0 = g("D9")
        /* unknown op 249 */
    }
}
function _Mh() {
    v-1 = []
    _d8 = undefined
    v0 = "-1"
    v0[(g("d8"))] = v0
    try {
        v0 = !((!(((g("navigator"))["plugins"]))))
        if (v0) {
            v-1 = g("navigator")
            v-1 = v-1["plugins"]
            v-1 = v-1[0]
            v-1 = !(v-1)
            v-1 = !(v-1)
        }
        v-1 = v0 && v-1
        if (v-1) {
            _j5 = undefined
            _pk = undefined
            v0 = ((g("navigator"))["plugins"])[0]
            v1 = /*op 11*/
            /* unknown op 65 */
        } else {
            v2 = g("d8")
            /* unknown op 249 */
        }
    } catch (err) {
        _Q8 = v0
        v0 = g("d8")
        /* unknown op 249 */
    } finally {
        /* unknown op 249 */
    }
    /* unknown op 249 */
}
function _kT() {
    v-1 = []
    if (!(((g("window"))["crossOriginIsolated"]))) {
        _DC = undefined
        if ((typeof ((g("window"))["SharedArrayBuffer"])) === "undefined") {
        } else {
        }
        v2[(g("DC"))] = v2
        v2 = g("DC")
        /* unknown op 249 */
    } else {
        /* unknown op 249 */
    }
}
function _Ip() {
    v-1 = []
    if ((g("Object"))["getOwnPropertyDescriptors"]) {
        v0 = ((((g("Object"))["keys"])((((g("Object"))["getOwnPropertyDescriptors"])((g("navigator"))))))["join"])(",")
    } else {
    }
    /* unknown op 249 */
}
function _Sh() {
    v-1 = []
    try {
        _z = undefined
        v0 = 0
        v0[(g("z"))] = v0
        v0 = !((!((g("navigator")))))
        if (v0) {
            v-1 = g("navigator")
            v-1 = v-1["languages"]
            v-1 = !(v-1)
            v-1 = !(v-1)
        }
        v-1 = v0 && v-1
        if (v-1) {
            v0 = ((g("navigator"))["languages"])["length"]
            v0[(g("z"))] = v0
        }
        v0 = ((g("z"))["toString"])()
        /* unknown op 249 */
    } catch (err) {
        _hN = v0
        /* unknown op 249 */
    } finally {
        /* unknown op 249 */
    }
    /* unknown op 249 */
}