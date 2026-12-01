local hits=0
local function foo(t)
    hits=hits+1
    t.x=t.x
    return t.x
end
local function f()
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        sum=sum+foo(rec)+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,hits
end
return f()
