local function f()
    local fns={}
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        fns[i]=function() return rec.x end
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,fns[1]()
end
return f()
