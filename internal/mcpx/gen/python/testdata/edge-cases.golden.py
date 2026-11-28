# generated — do not edit · tools-hash 2bf4049af2a871bba9e345e1443de3ea4708cc6aaab0ff956edbffbba3b53533 · generator test-1
"""MCP server edge-cases: generated bindings, one function per tool."""
from __future__ import annotations

from typing import Any, Dict, List, Literal, Optional, TypedDict, Union, cast

from dun_mcp._runtime import McpError, Result, call_tool  # noqa: F401

SERVER = "edge-cases"
TOOLS_HASH = "2bf4049af2a871bba9e345e1443de3ea4708cc6aaab0ff956edbffbba3b53533"


RefCycle_A = TypedDict("RefCycle_A", {
    "b": "RefCycle_B",
}, total=False)

RefCycle_B = TypedDict("RefCycle_B", {
    "a": "RefCycle_A",
}, total=False)

_RefCycle_Node_req = TypedDict("_RefCycle_Node_req", {
    "name": "str",
})
_RefCycle_Node_opt = TypedDict("_RefCycle_Node_opt", {
    "children": "List[RefCycle_Node]",
}, total=False)


class RefCycle_Node(_RefCycle_Node_req, _RefCycle_Node_opt):
    pass

_RefCycle_Root_req = TypedDict("_RefCycle_Root_req", {
    "tree": "RefCycle_Node",
})
_RefCycle_Root_opt = TypedDict("_RefCycle_Root_opt", {
    "a": "RefCycle_A",
    "again": "RefCycle_Root",
}, total=False)


class RefCycle_Root(_RefCycle_Root_req, _RefCycle_Root_opt):
    pass


def ref_cycle(*, tree: RefCycle_Node, a: Optional[RefCycle_A] = None, again: Optional[RefCycle_Root] = None, **extra: Any) -> Result:
    """Tree with a self-referencing node, a mutual cycle and root recursion.
    
    Args:
        tree:
            name:
            children: (optional)
        a: (optional)
            b: (optional)
                a: (optional)
        again: (optional)
            tree:
                name:
                children: (optional)
            a: (optional)
                b: (optional)
                    a: (optional)
            again: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"tree": tree}
    if a is not None:
        _args["a"] = a
    if again is not None:
        _args["again"] = again
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "ref_cycle", _args, "aa86d69cce1f4195f368e8df9de921f906fef1a4b57cf933e3148b3517a2ccf7", typed=False))


OneofObjects_ShapeV0 = TypedDict("OneofObjects_ShapeV0", {
    "kind": "Literal[\"circle\"]",
    "r": "float",
})

OneofObjects_ShapeV1 = TypedDict("OneofObjects_ShapeV1", {
    "kind": "Literal[\"square\"]",
    "side": "float",
})

_OneofObjects_TargetV0_req = TypedDict("_OneofObjects_TargetV0_req", {
    "id": "str",
})
_OneofObjects_TargetV0_opt = TypedDict("_OneofObjects_TargetV0_opt", {
    "path": "str",
}, total=False)


class OneofObjects_TargetV0(_OneofObjects_TargetV0_req, _OneofObjects_TargetV0_opt):
    pass

_OneofObjects_TargetV1_req = TypedDict("_OneofObjects_TargetV1_req", {
    "path": "str",
})
_OneofObjects_TargetV1_opt = TypedDict("_OneofObjects_TargetV1_opt", {
    "id": "str",
}, total=False)


class OneofObjects_TargetV1(_OneofObjects_TargetV1_req, _OneofObjects_TargetV1_opt):
    pass


def oneof_objects(*, shape: Union[OneofObjects_ShapeV0, OneofObjects_ShapeV1], target: Optional[Union[OneofObjects_TargetV0, OneofObjects_TargetV1]] = None, **extra: Any) -> Result:
    """MCP tool oneof_objects.
    
    Args:
        shape: A shape.
        target: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"shape": shape}
    if target is not None:
        _args["target"] = target
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "oneof_objects", _args, "fde845707cb66de2af56ab5458eca273b07edc0dd02ac7edaad4ee43073976dc", typed=False))


def mixed_enum(*, v: Any = None, c: Optional[Literal[42]] = None, typed: Optional[Literal["x", "y"]] = None, **extra: Any) -> Result:
    """MCP tool mixed_enum.
    
    Args:
        v: (optional)
        c: (optional)
        typed: (optional; default \"x\")
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if v is not None:
        _args["v"] = v
    if c is not None:
        _args["c"] = c
    if typed is not None:
        _args["typed"] = typed
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "mixed_enum", _args, "5a5eb92c4d72ffeaed98201468f626c94d23f1072af512bb7da18f6cab91ef1a", typed=False))


_NestedArrays_GridItemItem_req = TypedDict("_NestedArrays_GridItemItem_req", {
    "x": "int",
})
_NestedArrays_GridItemItem_opt = TypedDict("_NestedArrays_GridItemItem_opt", {
    "tags": "List[str]",
}, total=False)


class NestedArrays_GridItemItem(_NestedArrays_GridItemItem_req, _NestedArrays_GridItemItem_opt):
    pass


def nested_arrays(*, grid: Optional[List[List[NestedArrays_GridItemItem]]] = None, anything: Optional[List[Any]] = None, **extra: Any) -> Result:
    """MCP tool nested_arrays.
    
    Args:
        grid: (optional)
        anything: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if grid is not None:
        _args["grid"] = grid
    if anything is not None:
        _args["anything"] = anything
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "nested_arrays", _args, "ab9a6b5ac6d0b1580dfb4028d10dfeb607aeb090047c35c73d4c1cfb94ac988b", typed=False))


AdditionalProps_Labels = TypedDict("AdditionalProps_Labels", {
    "name": "str",
}, total=False)

AdditionalProps_Closed = TypedDict("AdditionalProps_Closed", {
    "a": "str",
}, total=False)

AdditionalProps_ReqOnly = TypedDict("AdditionalProps_ReqOnly", {
    "must": "float",
})


def additional_props(*, counts: Optional[Dict[str, int]] = None, labels: Optional[AdditionalProps_Labels] = None, closed: Optional[AdditionalProps_Closed] = None, open_: Optional[Dict[str, Any]] = None, keyed: Optional[Dict[str, bool]] = None, reqOnly: Optional[AdditionalProps_ReqOnly] = None) -> Result:
    """MCP tool additional_props.
    
    Args:
        counts: (optional)
        labels: (optional)
            name: (optional)
        closed: (optional)
            a: (optional)
        open_ (wire name \"open\"): (optional)
        keyed: (optional)
        reqOnly: (optional)
            must:
    """
    _args: Dict[str, Any] = {}
    if counts is not None:
        _args["counts"] = counts
    if labels is not None:
        _args["labels"] = labels
    if closed is not None:
        _args["closed"] = closed
    if open_ is not None:
        _args["open"] = open_
    if keyed is not None:
        _args["keyed"] = keyed
    if reqOnly is not None:
        _args["reqOnly"] = reqOnly
    return cast(Result, call_tool(SERVER, "additional_props", _args, "4d89bd3e3f6248d43d385880ed6cca006ce210e54c85ef9d4166fec620a2629e", typed=False))


def nullable(*, typeArray: Optional[str] = None, anyOfNull: Optional[Literal["light", "dark"]] = None, openapi: Optional[int] = None, multi: Optional[Union[int, str, List[bool]]] = None, **extra: Any) -> Result:
    """MCP tool nullable.
    
    Args:
        typeArray: string or null (optional)
        anyOfNull: (optional)
        openapi: (optional)
        multi: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if typeArray is not None:
        _args["typeArray"] = typeArray
    if anyOfNull is not None:
        _args["anyOfNull"] = anyOfNull
    if openapi is not None:
        _args["openapi"] = openapi
    if multi is not None:
        _args["multi"] = multi
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "nullable", _args, "5f2d0072ced4c719bbf196d3e2d19dbda5f67e448df4ae127878a4e04454a0fb", typed=False))


DeepNesting_L1L2L3L4ItemL5 = TypedDict("DeepNesting_L1L2L3L4ItemL5", {
    "l6": "str",
})

DeepNesting_L1L2L3L4Item = TypedDict("DeepNesting_L1L2L3L4Item", {
    "l5": "DeepNesting_L1L2L3L4ItemL5",
}, total=False)

DeepNesting_L1L2L3 = TypedDict("DeepNesting_L1L2L3", {
    "l4": "List[DeepNesting_L1L2L3L4Item]",
}, total=False)

DeepNesting_L1L2 = TypedDict("DeepNesting_L1L2", {
    "l3": "DeepNesting_L1L2L3",
}, total=False)

DeepNesting_L1 = TypedDict("DeepNesting_L1", {
    "l2": "DeepNesting_L1L2",
}, total=False)


def deep_nesting(*, l1: Optional[DeepNesting_L1] = None, **extra: Any) -> Result:
    """MCP tool deep_nesting.
    
    Args:
        l1: (optional)
            l2: (optional)
                l3: (optional)
                    l4: (optional)
                            l5: (optional)
                                l6: deep
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if l1 is not None:
        _args["l1"] = l1
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "deep_nesting", _args, "0701dea0796fdfae8eef24f180af0579bf6feda9a00ef1b8c3bdc354d1805c01", typed=False))


def keyword_names(*, class_: str, hyphen_name: str, from_: Optional[str] = None, type_: Optional[str] = None, import_: Optional[bool] = None, def_: Optional[int] = None, lambda_: Optional[float] = None, None_: None = None, default: Optional[str] = None, function: Optional[str] = None, with_space: Optional[str] = None, x_y: Optional[str] = None, _weird: Optional[str] = None, _123start: Optional[str] = None, a_b_c: Optional[str] = None, na_ve: Optional[str] = None, kwargs: Optional[Dict[str, Any]] = None, self: Optional[str] = None, args: Optional[List[Any]] = None, __proto__: Optional[str] = None, constructor: Optional[str] = None, **extra: Any) -> Result:
    """Property names that are keywords, builtins or not identifiers.
    
    Args:
        class_ (wire name \"class\"):
        from_ (wire name \"from\"): (optional)
        type_ (wire name \"type\"): (optional)
        import_ (wire name \"import\"): (optional)
        def_ (wire name \"def\"): (optional)
        lambda_ (wire name \"lambda\"): (optional)
        None_ (wire name \"None\"): (optional)
        default: (optional)
        function: (optional)
        hyphen_name (wire name \"hyphen-name\"):
        with_space (wire name \"with space\"): (optional)
        x_y (wire name \"x.y\"): (optional)
        _weird (wire name \"$weird\"): (optional)
        _123start (wire name \"123start\"): (optional)
        a_b_c (wire name \"a/b~c\"): (optional)
        na_ve (wire name \"naïve\"): (optional)
        kwargs: (optional)
        self: (optional)
        args: (optional)
        __proto__: (optional)
        constructor: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {"class": class_, "hyphen-name": hyphen_name}
    if from_ is not None:
        _args["from"] = from_
    if type_ is not None:
        _args["type"] = type_
    if import_ is not None:
        _args["import"] = import_
    if def_ is not None:
        _args["def"] = def_
    if lambda_ is not None:
        _args["lambda"] = lambda_
    if None_ is not None:
        _args["None"] = None_
    if default is not None:
        _args["default"] = default
    if function is not None:
        _args["function"] = function
    if with_space is not None:
        _args["with space"] = with_space
    if x_y is not None:
        _args["x.y"] = x_y
    if _weird is not None:
        _args["$weird"] = _weird
    if _123start is not None:
        _args["123start"] = _123start
    if a_b_c is not None:
        _args["a/b~c"] = a_b_c
    if na_ve is not None:
        _args["naïve"] = na_ve
    if kwargs is not None:
        _args["kwargs"] = kwargs
    if self is not None:
        _args["self"] = self
    if args is not None:
        _args["args"] = args
    if __proto__ is not None:
        _args["__proto__"] = __proto__
    if constructor is not None:
        _args["constructor"] = constructor
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "keyword-names", _args, "2790b1a3523bc928eee529adb60298fd3e313bde30dd946e3eebbb4764470d03", typed=False))


AllOf_Base = TypedDict("AllOf_Base", {
    "id": "str",
})

AllOf_Merged = TypedDict("AllOf_Merged", {
    "id": "str",
    "extra": "int",
})

_AllOf_RefSiblings_req = TypedDict("_AllOf_RefSiblings_req", {
    "id": "str",
})
_AllOf_RefSiblings_opt = TypedDict("_AllOf_RefSiblings_opt", {
    "more": "bool",
}, total=False)


class AllOf_RefSiblings(_AllOf_RefSiblings_req, _AllOf_RefSiblings_opt):
    pass


def all_of(*, merged: Optional[AllOf_Merged] = None, wrapped: Optional[AllOf_Base] = None, bounds: Optional[int] = None, conflict: Any = None, refSiblings: Optional[AllOf_RefSiblings] = None, **extra: Any) -> Result:
    """MCP tool all_of.
    
    Args:
        merged: Base plus extra. (optional)
            id:
            extra:
        wrapped: A single ref wrapped to carry a description. (optional)
            id:
        bounds: (optional)
        conflict: (optional; any JSON value: allOf: members disagree on type (\"string\" vs \"integer\"))
        refSiblings: 2019-09 $ref with siblings (optional)
            id:
            more: (optional)
        extra: further arguments, sent as given.
    
    Note: inputSchema#/properties/conflict: allOf: members disagree on type (\"string\" vs \"integer\")
    """
    _args: Dict[str, Any] = {}
    if merged is not None:
        _args["merged"] = merged
    if wrapped is not None:
        _args["wrapped"] = wrapped
    if bounds is not None:
        _args["bounds"] = bounds
    if conflict is not None:
        _args["conflict"] = conflict
    if refSiblings is not None:
        _args["refSiblings"] = refSiblings
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "all_of", _args, "b8aba02d42d7b953d92ba3e0d4ae1260525528e26b4e2f26927ee01033185d3f", typed=False))


def fallbacks(*, tuple_: Any = None, oldTuple: Any = None, patterned: Any = None, cond: Any = None, negated: Any = None, deps: Any = None, remote: Any = None, anchor: Any = None, missing: Any = None, uneval: Any = None, has: Any = None, lookahead: Optional[str] = None, never: Any = None, both: Any = None, untypedMix: Any = None, badType: Any = None, **extra: Any) -> Result:
    """Each property uses a keyword the IR does not support.
    
    Args:
        tuple_ (wire name \"tuple\"): (optional; any JSON value: prefixItems is not supported)
        oldTuple: (optional; any JSON value: tuple items (items as an array) are not supported)
        patterned: (optional; any JSON value: patternProperties is not supported)
        cond: (optional; any JSON value: if is not supported)
        negated: (optional; any JSON value: not is not supported)
        deps: (optional; any JSON value: dependentRequired is not supported)
        remote: (optional; any JSON value: remote $ref \"https://example.com/schema.json\" is not supported)
        anchor: (optional; any JSON value: anchor $ref \"#thing\" is not supported)
        missing: (optional; any JSON value: unresolved $ref \"#/$defs/Nope\")
        uneval: (optional; any JSON value: unevaluatedProperties is not supported)
        has: (optional; any JSON value: contains is not supported)
        lookahead: (optional)
        never: (optional; any JSON value: false schema (no value is valid))
        both: (optional; any JSON value: anyOf and oneOf together are not supported)
        untypedMix: (optional; any JSON value: keywords for several types (object, array) and no type)
        badType: (optional; any JSON value: unknown type \"date\")
        extra: further arguments, sent as given.
    
    Note: inputSchema#/properties/tuple: prefixItems is not supported
    Note: inputSchema#/properties/oldTuple: tuple items (items as an array) are not supported
    Note: inputSchema#/properties/patterned: patternProperties is not supported
    Note: inputSchema#/properties/cond: if is not supported
    Note: inputSchema#/properties/negated: not is not supported
    Note: inputSchema#/properties/deps: dependentRequired is not supported
    Note: inputSchema#/properties/remote: remote $ref \"https://example.com/schema.json\" is not supported
    Note: inputSchema#/properties/anchor: anchor $ref \"#thing\" is not supported
    Note: inputSchema#/properties/missing: unresolved $ref \"#/$defs/Nope\"
    Note: inputSchema#/properties/uneval: unevaluatedProperties is not supported
    Note: inputSchema#/properties/has: contains is not supported
    Note: inputSchema#/properties/lookahead: pattern \"^(?!x).*$\" is not RE2; not checked
    Note: inputSchema#/properties/never: false schema (no value is valid)
    Note: inputSchema#/properties/both: anyOf and oneOf together are not supported
    Note: inputSchema#/properties/untypedMix: keywords for several types (object, array) and no type
    Note: inputSchema#/properties/badType: unknown type \"date\"
    """
    _args: Dict[str, Any] = {}
    if tuple_ is not None:
        _args["tuple"] = tuple_
    if oldTuple is not None:
        _args["oldTuple"] = oldTuple
    if patterned is not None:
        _args["patterned"] = patterned
    if cond is not None:
        _args["cond"] = cond
    if negated is not None:
        _args["negated"] = negated
    if deps is not None:
        _args["deps"] = deps
    if remote is not None:
        _args["remote"] = remote
    if anchor is not None:
        _args["anchor"] = anchor
    if missing is not None:
        _args["missing"] = missing
    if uneval is not None:
        _args["uneval"] = uneval
    if has is not None:
        _args["has"] = has
    if lookahead is not None:
        _args["lookahead"] = lookahead
    if never is not None:
        _args["never"] = never
    if both is not None:
        _args["both"] = both
    if untypedMix is not None:
        _args["untypedMix"] = untypedMix
    if badType is not None:
        _args["badType"] = badType
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "fallbacks", _args, "14e701de94c96a9e711f448980708ed5f6f2441f12156d020772f07fcd42d43c", typed=False))


Draft4_Thing = str

Draft4_UntypedObject = TypedDict("Draft4_UntypedObject", {
    "a": "str",
}, total=False)


def draft4(*, n: Optional[float] = None, ref: Optional[Draft4_Thing] = None, untypedObject: Optional[Draft4_UntypedObject] = None, empty: Any = None, **extra: Any) -> Result:
    """MCP tool draft4.
    
    Args:
        n: (optional)
        ref: (optional)
        untypedObject: (optional)
            a: (optional)
        empty: (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if n is not None:
        _args["n"] = n
    if ref is not None:
        _args["ref"] = ref
    if untypedObject is not None:
        _args["untypedObject"] = untypedObject
    if empty is not None:
        _args["empty"] = empty
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "draft4", _args, "fc857d89d337c6ea2f6eb1e5b26ebf67d9ab12dce128017d7feaee02f3306c53", typed=False))


def no_input_schema(**extra: Any) -> Result:
    """A tool with no inputSchema at all.
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "no_input_schema", _args, "08438483966683f93f63673efbdc587bac926f86b19593fa470c3272acc4d316", typed=False))


WithOutputOutput_Item = TypedDict("WithOutputOutput_Item", {
    "id": "str",
}, total=False)

_WithOutputOutput_req = TypedDict("_WithOutputOutput_req", {
    "ok": "bool",
})
_WithOutputOutput_opt = TypedDict("_WithOutputOutput_opt", {
    "items": "List[WithOutputOutput_Item]",
}, total=False)


class WithOutputOutput(_WithOutputOutput_req, _WithOutputOutput_opt):
    pass


def with_output(**extra: Any) -> WithOutputOutput:
    """With Output
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast("WithOutputOutput", call_tool(SERVER, "with_output", _args, "69671ffa94421827219e53963aa569d54a668d2d80b9c86d6f332043fe237276", typed=True))


def injection(*, q_uote: Optional[str] = None, mode: Optional[Literal["a'b", "c\"d", "`e`", "\"\"\"", "${x}", "\\"]] = None, __import____os___system__x__: Optional[str] = None, line_break: Optional[str] = None, **extra: Any) -> Result:
    """Ends a docstring \"\"\" and a comment */ and a template ${process.exit(1)} `rm -rf /`
    new line # not a comment\x00nul
    
    Args:
        q_uote (wire name \"q\"uote\"): */ alert(1) /* (optional)
        mode: (optional)
        __import____os___system__x__ (wire name \"__import__('os').system('x')\"): (optional)
        line_break (wire name \"line
    break\"): (optional; default \"\\\"\\\"\\\"\\nexit()\")
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if q_uote is not None:
        _args["q\"uote"] = q_uote
    if mode is not None:
        _args["mode"] = mode
    if __import____os___system__x__ is not None:
        _args["__import__('os').system('x')"] = __import____os___system__x__
    if line_break is not None:
        _args["line\nbreak"] = line_break
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "injection", _args, "5a2242236df58046badf3e2b0a75cc550e77e913e6e54a09c0df5aa6f72b7cdd", typed=False))


def annotations_(*, old: Optional[str] = None, when: Optional[str] = None, x_ext: Optional[str] = None, **extra: Any) -> Result:
    """MCP tool annotations.
    
    Args:
        old: (optional; default \"a\"; deprecated)
        when: (optional)
        x_ext (wire name \"x-ext\"): (optional)
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    if old is not None:
        _args["old"] = old
    if when is not None:
        _args["when"] = when
    if x_ext is not None:
        _args["x-ext"] = x_ext
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "annotations", _args, "fbbe9f9b50cb13b814d34a3514724da662c8e46a4bc5c3a8904ff701cf9e2cbf", typed=False))
